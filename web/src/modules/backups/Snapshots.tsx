import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import {
  Download,
  FlaskConical,
  FileText,
  Folder,
  FolderOpen,
  RotateCcw,
  Trash2,
  Lock,
  LockOpen,
} from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  TableWrap,
} from "../../components/ui";
import { size } from "./format";
import { Facts, Status } from "../../components/workspace";
import { JobDialog } from "../jobs/Executions";
import Variables, { envOf, type Row } from "./Variables";
import { agentServers } from "./Repositories";
import { currentEdition } from "../../lib/edition";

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
  lastTest: { status: string; at: string } | null;
  hold?: { reason: string; by: string; expiresAt?: string };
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
    [holding, setHolding] = useState<Snapshot | null>(null),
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
          Every snapshot {currentEdition().product} knows of, in every
          repository: made by policies, or found in a repository and imported.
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
          removed from {currentEdition().product}. Its {d.snapshots} snapshots
          are kept here, and are still in the repository. To restore from them,
          add it again at the same location with its password and credentials.{" "}
          <button onClick={() => setReadding(d)}>Add {d.name} Again</button>
        </div>
      ))}
      {page?.items.length === 0 && (
        <Empty
          title="No Snapshots"
          action={
            Object.values(filter).some(Boolean) ? (
              <button
                type="button"
                onClick={() =>
                  setFilter({
                    policy: "",
                    repository: "",
                    host: "",
                    provenance: "",
                    from: "",
                    to: "",
                  })
                }
              >
                Clear Filters
              </button>
            ) : undefined
          }
        >
          Snapshots appear here after backups, and when a repository's catalog
          is synchronized or imported.
        </Empty>
      )}
      {page && page.items.length > 0 && (
        <TableWrap>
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
                <th>TESTED</th>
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
                    {s.hold && (
                      <small>
                        <Status tone="neutral">
                          Held: {s.hold.reason}
                          {s.hold.expiresAt &&
                            ` · until ${new Date(s.hold.expiresAt).toLocaleDateString()}`}
                        </Status>
                      </small>
                    )}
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
                          by {s.recordedBy || currentEdition().product}{" "}
                          {new Date(s.recordedAt).toLocaleDateString()}
                        </small>
                      </>
                    )}
                  </td>
                  <td>
                    {s.lastTest ? (
                      <>
                        <Badge
                          tone={s.lastTest.status === "passed" ? "good" : "bad"}
                        >
                          {s.lastTest.status === "passed"
                            ? "Restores"
                            : "Test failed"}
                        </Badge>
                        <small>
                          {new Date(s.lastTest.at).toLocaleDateString()}
                        </small>
                      </>
                    ) : (
                      <small className="muted">Not tested</small>
                    )}
                  </td>
                  <td>
                    <button
                      className="icon-button"
                      aria-label={"Test restoring " + s.snapshot.slice(0, 8)}
                      title="Restore into a temporary directory, read it back, and remove it"
                      disabled={!s.repositoryId || servers.length === 0}
                      onClick={async () => {
                        try {
                          const j = await api<{ id: string }>(
                            `/backup-snapshots/${s.id}/restore-test`,
                            "POST",
                            {},
                          );
                          setJob(j.id);
                        } catch (e) {
                          setError(message(e));
                        }
                      }}
                    >
                      <FlaskConical size={16} />
                    </button>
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
                      aria-label={
                        (s.hold ? "Release " : "Hold ") + s.snapshot.slice(0, 8)
                      }
                      title={
                        s.hold
                          ? "Release the hold: retention may forget it"
                          : "Hold: keep it through retention"
                      }
                      disabled={!s.policyId}
                      onClick={() => setHolding(s)}
                    >
                      {s.hold ? <LockOpen size={16} /> : <Lock size={16} />}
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
        </TableWrap>
      )}
      {page?.nextCursor && (
        <button onClick={() => void load(page.nextCursor)}>Load More</button>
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
      {holding && (
        <HoldDialog
          snapshot={holding}
          onClose={() => setHolding(null)}
          onDone={() => {
            setHolding(null);
            void load();
          }}
        />
      )}
      {restoring && (
        <ReviewedRestore
          snapshot={restoring.snapshot}
          servers={servers}
          paths={restoring.path ? [restoring.path] : undefined}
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
          {currentEdition().product}&rsquo;s catalog only.{" "}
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
            Remove Record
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
            Add Again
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
    [crossOk, setCrossOk] = useState(false),
    [listing, setListing] = useState<Listing | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // Another server than the one that made the snapshot receives the
  // repository's credentials: Core needs that confirmed with its name.
  const serverName = servers.find((s) => s.id === server)?.name ?? "",
    cross = !!server && serverName !== snapshot.host,
    confirmServer = cross && crossOk ? serverName : "";
  useEffect(() => {
    if (cross && !crossOk) {
      setListing(null);
      return;
    }
    setBusy(true);
    const q = new URLSearchParams({ path: dir });
    if (server) q.set("environmentId", server);
    if (confirmServer) q.set("confirmServer", confirmServer);
    void api<Listing>(`/backup-snapshots/${snapshot.id}/browse?${q}`)
      .then((l) => {
        setListing(l);
        setError("");
      })
      .catch((e) => setError(message(e)))
      .finally(() => setBusy(false));
  }, [dir, server, cross, crossOk, confirmServer, snapshot.id]);
  const parts = dir.split("/").filter(Boolean);
  // download asks for a single-use ticket, then follows it: Core streams
  // the file, or the directory as ZIP, from the snapshot.
  async function download(path: string, archive: boolean) {
    try {
      const t = await api<{ url: string; filename: string }>(
        `/backup-snapshots/${snapshot.id}/download`,
        "POST",
        { path, archive, environmentId: server, confirmServer },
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
          <select
            value={server}
            onChange={(e) => {
              setServer(e.target.value);
              setCrossOk(false);
            }}
          >
            <option value="">{snapshot.host} (made this snapshot)</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        {cross && (
          <label className="check">
            <input
              type="checkbox"
              checked={crossOk}
              onChange={(e) => setCrossOk(e.target.checked)}
            />
            Let {serverName} read this repository: it receives the
            repository&apos;s credentials
          </label>
        )}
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
              Restore This Directory
            </button>
          </span>
        )}
      </nav>
      <ErrorBox error={error} />
      {busy && (
        <LoadingPlaceholder label="Reading the snapshot…" kind="detail" />
      )}
      {listing && !busy && (
        <TableWrap>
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
        </TableWrap>
      )}
    </Modal>
  );
}

type RestorePlan = {
  id: string;
  snapshot: string;
  repository: string;
  server: string;
  origin: boolean;
  destination: string;
  target: string;
  paths: string[];
  overwrite: string;
  digest: string;
  confirm: string;
  sources: { path: string; status: string; reason?: string }[];
  plan: {
    restored: number;
    updated: number;
    unchanged: number;
    bytes: number;
    items: { action: string; path: string; size: number }[];
    truncated: boolean;
  };
};

const overwriteChoices: [string, string][] = [
  ["if-changed", "Overwrite files that differ from the backup"],
  ["if-newer", "Overwrite only files older than the backup"],
  ["always", "Overwrite every file the backup holds"],
  ["never", "Never overwrite; restore only missing files"],
];

// RecoverySteps shows where a restore is: recovery point, target, review,
// then validation after it runs.
function RecoverySteps({ current }: { current: number }) {
  const steps = ["Recovery point", "Target", "Review", "Validate"];
  return (
    <ol className="recovery-steps" aria-label="Restore steps">
      {steps.map((s, i) => (
        <li
          key={s}
          aria-current={i === current ? "step" : undefined}
          className={i < current ? "done" : i === current ? "current" : ""}
        >
          <span>{i + 1}</span>
          {s}
        </li>
      ))}
    </ol>
  );
}

// ReviewedRestore restores a snapshot, or selected paths of it, to where
// they were or into another directory: it plans the restore on the server
// first, shows what it would write and overwrite, and runs that plan.
function ReviewedRestore({
  snapshot,
  servers,
  paths: initialPaths,
  onClose,
  onQueued,
}: {
  snapshot: Snapshot;
  servers: Environment[];
  paths?: string[];
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const short = snapshot.snapshot.slice(0, 8);
  const [selected, setSelected] = useState(!!initialPaths?.length),
    [paths, setPaths] = useState((initialPaths ?? []).join("\n")),
    [destination, setDestination] = useState("directory"),
    [target, setTarget] = useState(""),
    [overwrite, setOverwrite] = useState("if-changed"),
    [server, setServer] = useState(""),
    [crossOk, setCrossOk] = useState(false),
    [plan, setPlan] = useState<RestorePlan | null>(null),
    [confirm, setConfirm] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  // Another server than the one that made the snapshot receives the
  // repository's credentials: Core needs that confirmed with its name.
  const serverName = servers.find((s) => s.id === server)?.name ?? "",
    cross = !!server && serverName !== snapshot.host;
  async function review(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      setPlan(
        await api<RestorePlan>("/backup-restores/plan", "POST", {
          snapshotId: snapshot.id,
          paths: selected
            ? paths
                .split("\n")
                .map((p) => p.trim())
                .filter(Boolean)
            : [],
          destination,
          target,
          overwrite,
          environmentId: server,
          confirmServer: cross && crossOk ? serverName : "",
        }),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function run() {
    if (!plan) return;
    setBusy(true);
    try {
      const j = await api<{ id: string }>(
        `/backup-restores/${plan.id}/run`,
        "POST",
        { digest: plan.digest, confirm },
      );
      onQueued(j.id);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  if (plan)
    return (
      <Modal title={"Review the restore of " + short} onClose={onClose} wide>
        <RecoverySteps current={2} />
        <ErrorBox error={error} />
        <p>
          {plan.destination === "original" ? (
            <>
              Restores <span className="mono">{plan.paths.join(", ")}</span>{" "}
              back where {plan.paths.length === 1 ? "it was" : "they were"} on{" "}
              {plan.server}.
            </>
          ) : (
            <>
              Restores{" "}
              {plan.paths.length ? (
                <span className="mono">{plan.paths.join(", ")}</span>
              ) : (
                "the whole snapshot"
              )}{" "}
              into <span className="mono">{plan.target}</span> on {plan.server}.
            </>
          )}{" "}
          {plan.origin
            ? "That Server made this snapshot."
            : `${snapshot.host} made this snapshot; ${plan.server} reads it instead.`}
        </p>
        <section className="backup-stats" aria-label="Restore plan">
          <div className="stat">
            <strong>{plan.plan.restored}</strong>
            <span>New</span>
          </div>
          <div className="stat">
            <strong>{plan.plan.updated}</strong>
            <span>Overwritten</span>
          </div>
          <div className="stat">
            <strong>{plan.plan.unchanged}</strong>
            <span>Unchanged</span>
          </div>
          <div className="stat">
            <strong>{size(plan.plan.bytes)}</strong>
            <span>Written</span>
          </div>
        </section>
        {plan.sources.some((p) => p.status === "skipped") && (
          <TableWrap>
            <p className="notice" role="note">
              {plan.sources.filter((p) => p.status === "skipped").length} of{" "}
              {plan.sources.length} paths will be skipped. Restoring them in
              place while containers use them could corrupt their data: stop the
              containers, plan the restore again, then start them.
            </p>
            <table aria-label="Planned paths">
              <thead>
                <tr>
                  <th>PATH</th>
                  <th>RESULT</th>
                </tr>
              </thead>
              <tbody>
                {plan.sources.map((p) => (
                  <tr key={p.path}>
                    <td className="mono">{p.path}</td>
                    <td>
                      <Badge tone={p.status === "skipped" ? "warn" : "good"}>
                        {p.status === "skipped" ? "Skipped" : "Restored"}
                      </Badge>
                      {p.reason && <small>{p.reason}</small>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        )}
        {plan.plan.items.length > 0 && (
          <TableWrap>
            <table aria-label="Planned changes">
              <thead>
                <tr>
                  <th>ACTION</th>
                  <th>PATH</th>
                  <th>SIZE</th>
                </tr>
              </thead>
              <tbody>
                {plan.plan.items.map((i) => (
                  <tr key={i.action + i.path}>
                    <td>
                      <Badge tone={i.action === "updated" ? "warn" : "good"}>
                        {i.action === "updated" ? "Overwrite" : "New"}
                      </Badge>
                    </td>
                    <td className="mono">{i.path}</td>
                    <td>{i.size ? size(i.size) : "—"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
            {plan.plan.truncated && (
              <p className="muted">
                Showing the first {plan.plan.items.length} changes.
              </p>
            )}
          </TableWrap>
        )}
        <Facts
          items={[
            [
              "Repository integrity",
              snapshot.lastTest
                ? `Last restore test ${snapshot.lastTest.status}, ${new Date(snapshot.lastTest.at).toLocaleString()}`
                : "Not restore-tested; the repository's own check is on Repositories",
            ],
            [
              "Application validation",
              "Not part of a restore. Afterwards, check the application, or run a restore test with recovery checks on this snapshot.",
            ],
          ]}
        />
        <p className="muted">
          When it runs, the restore plans again first, and stops without writing
          anything if the destination or the snapshot changed since this review.
        </p>
        {plan.confirm && (
          <Field
            label={
              plan.origin
                ? "Type " +
                  plan.confirm +
                  " to restore over the original location"
                : "Type " +
                  plan.confirm +
                  " to restore onto " +
                  plan.server +
                  ", which did not make this snapshot"
            }
          >
            <input
              className="mono"
              value={confirm}
              autoComplete="off"
              onChange={(e) => setConfirm(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={() => setPlan(null)}>
            Back
          </button>
          <Button
            busyLabel="Restoring…"
            className={plan.destination === "original" ? "danger" : "primary"}
            disabled={
              busy ||
              (!!plan.confirm && confirm !== plan.confirm) ||
              (plan.sources.length > 0 &&
                plan.sources.every((p) => p.status === "skipped"))
            }
            onClick={() => run()}
          >
            <RotateCcw size={16} />
            Restore
          </Button>
        </div>
      </Modal>
    );
  return (
    <Modal title={"Restore " + short} onClose={onClose} wide>
      <form onSubmit={review}>
        <RecoverySteps current={0} />
        <ErrorBox error={error} />
        <Facts
          items={[
            [
              "Snapshot",
              <code key="s" title={snapshot.snapshot}>
                {short}
              </code>,
            ],
            ["Taken", new Date(snapshot.time).toLocaleString()],
            ["From", snapshot.host],
            ["Repository", snapshot.repositoryName],
            ["Policy", snapshot.policyName || "Not from a policy"],
            [
              "Size",
              `${size(snapshot.bytes)} · ${snapshot.files.toLocaleString()} files`,
            ],
          ]}
        />
        <fieldset>
          <legend>What</legend>
          <label className="check">
            <input
              type="radio"
              name="what"
              checked={!selected}
              onChange={() => setSelected(false)}
            />
            The whole snapshot
          </label>
          <label className="check">
            <input
              type="radio"
              name="what"
              checked={selected}
              onChange={() => setSelected(true)}
            />
            Selected files and directories
          </label>
          {selected && (
            <Field
              label="Paths in the snapshot"
              hint="One per line, as Browse shows them, such as /srv/app/config.yml."
            >
              <textarea
                className="mono"
                rows={3}
                value={paths}
                onChange={(e) => setPaths(e.target.value)}
              />
            </Field>
          )}
        </fieldset>
        <fieldset>
          <legend>Target</legend>
          <label className="check">
            <input
              type="radio"
              name="where"
              checked={destination === "directory"}
              onChange={() => setDestination("directory")}
            />
            Isolated: into another directory, empty or new (recommended for
            drills; live data is untouched)
          </label>
          <label className="check">
            <input
              type="radio"
              name="where"
              checked={destination === "original"}
              onChange={() => setDestination("original")}
            />
            In place: back to the original location (overwrites live data; you
            confirm by typing the snapshot ID)
          </label>
          {destination === "directory" ? (
            <Field label="Directory on the Server">
              <input
                className="mono"
                value={target}
                onChange={(e) => setTarget(e.target.value)}
                required
              />
            </Field>
          ) : (
            <Field label="Existing files">
              <select
                value={overwrite}
                onChange={(e) => setOverwrite(e.target.value)}
              >
                {overwriteChoices.map(([v, l]) => (
                  <option key={v} value={v}>
                    {l}
                  </option>
                ))}
              </select>
            </Field>
          )}
        </fieldset>
        <Field
          label="Restore through"
          hint="By default the Server that made the snapshot, which must be online. Another Server receives the repository's credentials."
        >
          <select
            value={server}
            onChange={(e) => {
              setServer(e.target.value);
              setCrossOk(false);
            }}
          >
            <option value="">{snapshot.host} (made this snapshot)</option>
            {servers.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
        {cross && (
          <label className="check">
            <input
              type="checkbox"
              checked={crossOk}
              onChange={(e) => setCrossOk(e.target.checked)}
            />
            Let {serverName} read this repository: it receives the
            repository&apos;s credentials
          </label>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" type="submit" disabled={busy}>
            {busy ? "Planning…" : "Review Restore"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

// HoldDialog holds a snapshot through its policy's retention, or releases
// it. A hold is WeManageIt's protection, not storage immutability.
function HoldDialog({
  snapshot,
  onClose,
  onDone,
}: {
  snapshot: Snapshot;
  onClose: () => void;
  onDone: () => void;
}) {
  const short = snapshot.snapshot.slice(0, 8);
  const [reason, setReason] = useState(""),
    [until, setUntil] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      if (snapshot.hold)
        await api(`/backup-snapshots/${snapshot.id}/hold`, "DELETE");
      else
        await api(`/backup-snapshots/${snapshot.id}/hold`, "PUT", {
          reason,
          expiresAt: until ? new Date(until + "T23:59:59").toISOString() : null,
        });
      onDone();
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }
  return (
    <Modal
      title={(snapshot.hold ? "Release " : "Hold ") + short}
      onClose={onClose}
    >
      <form onSubmit={submit}>
        <ErrorBox error={error} />
        {snapshot.hold ? (
          <p>
            Held by {snapshot.hold.by}: {snapshot.hold.reason}. Once released,
            the next run of {snapshot.policyName} may forget it under its
            retention.
          </p>
        ) : (
          <>
            <p>
              Keeps this recovery point through {snapshot.policyName}'s
              retention in {snapshot.repositoryName} until you release it.
              Someone with the repository password can still delete it with
              restic directly; for that, use append-only or object-locked
              storage.
            </p>
            <Field label="Reason" hint="Recorded with your name in Activity.">
              <input
                value={reason}
                maxLength={300}
                required
                onChange={(e) => setReason(e.target.value)}
              />
            </Field>
            <Field
              label="Release automatically on"
              hint="Optional. Empty holds it until released."
            >
              <input
                type="date"
                value={until}
                onChange={(e) => setUntil(e.target.value)}
              />
            </Field>
          </>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            {snapshot.hold ? "Release Hold" : "Hold Snapshot"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
