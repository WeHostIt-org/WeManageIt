import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// The File Connections page of the File Sharing workspace
// (docs/FILE-SHARING.md): servers WeManageIt reaches as a client, over
// SFTP, FTPS or WebDAV, with the New Connection dialog and a folder
// browser, after the approved mockup (docs/design/file-sharing/
// connections.html), and the Transfer Jobs between shares and connections,
// whose pages open over this one (TransferJob.tsx). SSH Servers are listed
// for administrators and browsed where they live.
import { useCallback, useEffect, useState } from "react";
import { api, message, type User } from "../../lib/api";
import { useLive } from "../../lib/live";
import { detailHash } from "../../lib/workspaces";
import {
  Empty,
  ErrorBox,
  Field,
  LiveNotice,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import { Panel, Status, bytes } from "../../components/workspace";
import type { Workspace } from "../workspaces/shared";
import type { Credential } from "../files/api";
import {
  connectionAddress,
  connectionProblem,
  connectionProtocolLabel,
  credentialText,
  credentialType,
  defaultPort,
  folderCrumbs,
  joinRemote,
  lastCheckText,
  modeLabel,
  runText,
  savedByText,
  scheduleText,
  testText,
  usedByText,
  whenText,
  type ConnectionProtocol,
  type ConnectionTest,
  type FileConnection,
  type FileConnectionInput,
  type RemoteListing,
  type TransferEnd,
  type TransferJob,
} from "./model";
import TransferJobPage, { openJob, useJobLocation } from "./TransferJob";
import "./fileshare.css";
import { formatDateTime } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

export default function Connections({ user }: { user?: User }) {
  const job = useJobLocation();
  return job ? (
    <TransferJobPage key={job} id={job} user={user} />
  ) : (
    <ConnectionList />
  );
}

function ConnectionList() {
  const [list, setList] = useState<FileConnection[] | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [protocol, setProtocol] = useState("");
  const [editing, setEditing] = useState<FileConnection | "new" | null>(null);
  const [browsing, setBrowsing] = useState<FileConnection | null>(null);
  const [testing, setTesting] = useState<Record<string, string>>({});
  const load = useCallback(async () => {
    try {
      setList(await api<FileConnection[]>("/file-connections"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  const { stale } = useLive(["api:/file-connections"], load, {
    dirty: () => !!editing,
  });
  async function test(c: FileConnection) {
    setTesting((t) => ({ ...t, [c.id]: "Testing…" }));
    try {
      const r = await api<ConnectionTest>(
        `/file-connections/${c.id}/test`,
        "POST",
      );
      setTesting((t) => ({ ...t, [c.id]: testText(r) }));
    } catch (e) {
      setTesting((t) => ({ ...t, [c.id]: message(e) }));
    }
    void load();
  }
  const q = query.trim().toLowerCase();
  const shown = (list ?? []).filter(
    (c) =>
      (!protocol || c.protocol === protocol) &&
      (!q ||
        [c.name, c.host, c.basePath, c.credentialName, ...(c.usedBy ?? [])]
          .join(" ")
          .toLowerCase()
          .includes(q)),
  );
  return (
    <>
      <SectionTitle
        helpDoc="fileshare"
        eyebrow="FILE SHARING"
        title="File Connections"
        description="Servers WeManageIt reaches as a client: to browse, or to put a gateway share in front of."
        action={
          <button className="primary" onClick={() => setEditing("new")}>
            New Connection
          </button>
        }
      />
      <LiveNotice stale={stale} onReload={load} />
      <ErrorBox error={error} />
      <Panel title="File Connections" flush>
        <div className="toolbar">
          <input
            type="search"
            placeholder="Filter"
            aria-label="Filter connections"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
          />
          <select
            aria-label="Protocol"
            value={protocol}
            onChange={(e) => setProtocol(e.target.value)}
          >
            <option value="">All Protocols</option>
            <option value="sftp">SFTP</option>
            <option value="ftps">FTPS</option>
            <option value="webdav">WebDAV</option>
            <option disabled>SMB (Later)</option>
            <option disabled>NFS (Later)</option>
          </select>
        </div>
        {!list ? (
          !error && <LoadingPlaceholder label="Loading connections…" inset />
        ) : shown.length === 0 ? (
          <Empty
            title={list.length ? "No Connection Matches" : "No Connections Yet"}
            action={
              list.length ? (
                <button
                  type="button"
                  onClick={() => {
                    setQuery("");
                    setProtocol("");
                  }}
                >
                  Clear Filters
                </button>
              ) : (
                <button type="button" onClick={() => setEditing("new")}>
                  New Connection
                </button>
              )
            }
          >
            <HelpTip as="span" doc="fileshare">
              A File Connection signs in to an SFTP, FTPS or WebDAV server, so
              you can browse it or share a folder on it.
            </HelpTip>
          </Empty>
        ) : (
          <TableWrap>
            <table aria-label="File Connections">
              <thead>
                <tr>
                  <th>Connection</th>
                  <th>Protocol</th>
                  <th>Address</th>
                  <th>Credential</th>
                  <th>Used By</th>
                  <th>Last Check</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {shown.map((c) => {
                  const addr = connectionAddress(c);
                  const check = lastCheckText(c);
                  const ssh = c.source === "ssh-server";
                  return (
                    <tr key={c.source + c.id}>
                      <td>
                        {ssh ? (
                          <a
                            href={detailHash({
                              kind: "ssh",
                              server: c.id,
                              tab: "files",
                            })}
                          >
                            {c.name} (SSH Server)
                          </a>
                        ) : (
                          <button
                            type="button"
                            className="link-button"
                            onClick={() => setEditing(c)}
                          >
                            {c.name}
                          </button>
                        )}
                        <span className="fs-sub">{savedByText(c)}</span>
                      </td>
                      <td>{connectionProtocolLabel(c)}</td>
                      <td className="mono">
                        {addr.address}
                        {addr.folder && (
                          <span className="fs-sub">{addr.folder}</span>
                        )}
                      </td>
                      <td>{credentialText(c)}</td>
                      <td>{usedByText(c.usedBy)}</td>
                      <td>
                        <span title={check.title || undefined}>
                          <Status tone={check.tone}>{check.text}</Status>
                        </span>
                        {testing[c.id] && (
                          <span className="fs-sub" role="status">
                            {testing[c.id]}
                          </span>
                        )}
                      </td>
                      <td>
                        <span className="fs-actions">
                          {ssh ? (
                            <a
                              className="link-button"
                              href={detailHash({
                                kind: "ssh",
                                server: c.id,
                                tab: "files",
                              })}
                            >
                              Browse
                            </a>
                          ) : (
                            <>
                              <button
                                type="button"
                                className="link-button"
                                onClick={() => setBrowsing(c)}
                              >
                                Browse
                              </button>
                              <Button
                                busyLabel="Testing…"
                                type="button"
                                className="link-button"
                                disabled={testing[c.id] === "Testing…"}
                                onClick={() => test(c)}
                              >
                                Test
                              </Button>
                            </>
                          )}
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
        <div className="table-footer">
          <span>
            Private network addresses are only reachable for connections an
            administrator saved. Cloud metadata addresses never are.
          </span>
        </div>
      </Panel>
      <TransferJobs />
      {editing && (
        <ConnectionDialog
          connection={editing === "new" ? undefined : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            void load();
          }}
        />
      )}
      {browsing && (
        <BrowseDialog connection={browsing} onClose={() => setBrowsing(null)} />
      )}
    </>
  );
}

/** endCell names a job's source or target, with its folder unless it is
 * the root. */
function endCell(e: TransferEnd) {
  return (
    <>
      {e.name ||
        (e.kind === "share" ? "Unavailable Share" : "Unavailable Connection")}
      {e.path && e.path !== "/" && (
        <>
          {" "}
          <span className="mono">{e.path}</span>
        </>
      )}
    </>
  );
}

/** TransferJobs lists the Transfer Jobs, each opening on its own page. */
function TransferJobs() {
  const [list, setList] = useState<TransferJob[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setList(await api<TransferJob[]>("/transfer-jobs"));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  useLive(["api:/transfer-jobs"], load);
  return (
    <Panel
      title="Transfer Jobs"
      flush
      action={
        <button className="primary" onClick={() => openJob("new")}>
          New Transfer Job
        </button>
      }
    >
      <ErrorBox error={error} />
      {!list ? (
        !error && <LoadingPlaceholder label="Loading Transfer Jobs…" inset />
      ) : list.length === 0 ? (
        <Empty
          title="No Transfer Jobs Yet"
          action={
            <button type="button" onClick={() => openJob("new")}>
              New Transfer Job
            </button>
          }
        >
          <HelpTip as="span" doc="fileshare">
            A Transfer Job copies, moves or syncs files between shares and File
            Connections, on a schedule or when run.
          </HelpTip>
        </Empty>
      ) : (
        <TableWrap>
          <table aria-label="Transfer Jobs">
            <thead>
              <tr>
                <th>Job</th>
                <th>Mode</th>
                <th>FROM → TO</th>
                <th>Schedule</th>
                <th>Last Run</th>
                <th>Next Run</th>
              </tr>
            </thead>
            <tbody>
              {list.map((j) => {
                const last = runText(j.runs?.[0]);
                return (
                  <tr key={j.id}>
                    <td>
                      <button
                        type="button"
                        className="link-button"
                        onClick={() => openJob(j.id)}
                      >
                        {j.name}
                      </button>
                      {j.flowMissing ? (
                        <span className="fs-sub">Flow Missing</span>
                      ) : (
                        j.editedInFlowBuilder && (
                          <span className="fs-sub">Edited in Flow Builder</span>
                        )
                      )}
                    </td>
                    <td>{modeLabel(j.mode)}</td>
                    <td>
                      {endCell(j.source)} → {endCell(j.target)}
                    </td>
                    <td>{scheduleText(j.schedule)}</td>
                    <td>
                      <span title={last.title || undefined}>
                        <Status tone={last.tone}>{last.text}</Status>
                      </span>
                    </td>
                    <td>
                      {j.nextRun
                        ? whenText(j.nextRun)
                        : j.schedule.kind === "manual"
                          ? "Only When Run"
                          : "—"}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
    </Panel>
  );
}

const choices: [ConnectionProtocol | "later", string, string][] = [
  ["sftp", "SFTP", "SSH Credential, pinned host key"],
  ["ftps", "FTPS", "Explicit or implicit TLS"],
  ["webdav", "WebDAV", "HTTPS URL"],
  ["later", "SMB, NFS", "Later"],
];

/** ConnectionDialog adds a connection, or changes one (its protocol then
 * stays). */
function ConnectionDialog({
  connection,
  onClose,
  onSaved,
}: {
  connection?: FileConnection;
  onClose: () => void;
  onSaved: (c: FileConnection) => void;
}) {
  const c = connection;
  const [protocol, setProtocol] = useState<ConnectionProtocol>(
    c?.protocol ?? "sftp",
  );
  const [tls, setTls] = useState<"explicit" | "implicit">(
    c?.options.tls === "implicit" ? "implicit" : "explicit",
  );
  const [name, setName] = useState(c?.name ?? "");
  const [host, setHost] = useState(c?.host ?? "");
  const [port, setPort] = useState(String(c?.port ?? defaultPort("sftp")));
  const [basePath, setBasePath] = useState(c?.basePath ?? "");
  const [pin, setPin] = useState(c?.options.pinCertificate ?? false);
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspace, setWorkspace] = useState(c?.workspaceId ?? "");
  const [credentials, setCredentials] = useState<Credential[] | null>(null);
  const [credential, setCredential] = useState(c?.credentialId ?? "");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [test, setTest] = useState<{ ok: boolean; text: string } | null>(null);
  useEffect(() => {
    api<Workspace[]>("/workspaces")
      .then((list) => {
        setWorkspaces(list);
        setWorkspace(
          (w) => w || list.find((x) => x.default)?.id || list[0]?.id || "",
        );
      })
      .catch((e) => setError(message(e)));
  }, []);
  const type = credentialType(protocol);
  useEffect(() => {
    if (!workspace) return;
    let live = true;
    setCredentials(null);
    api<Credential[]>(
      "/connection-resources?workspaceId=" + encodeURIComponent(workspace),
    )
      .then((all) => {
        if (!live) return;
        const list = all.filter((x) => x.type === type);
        setCredentials(list);
        setCredential((v) =>
          list.some((x) => x.id === v) ? v : (list[0]?.id ?? ""),
        );
      })
      .catch((e) => live && (setCredentials([]), setError(message(e))));
    return () => {
      live = false;
    };
  }, [workspace, type]);
  // The port follows the protocol while it is still the usual one.
  function choose(p: ConnectionProtocol, t = tls) {
    if (String(defaultPort(protocol, tls)) === port.trim() || !port.trim())
      setPort(String(defaultPort(p, t)));
    setProtocol(p);
    setTls(t);
  }
  const problem = connectionProblem({
    name,
    host,
    port,
    basePath,
    credentialId: credential,
  });
  async function save(e: React.FormEvent) {
    e.preventDefault();
    if (problem) return setError(problem);
    setBusy(true);
    setError("");
    const input: FileConnectionInput = {
      name: name.trim(),
      protocol,
      host: host.trim(),
      port: Number(port),
      basePath: basePath.trim() || "/",
      workspaceId: workspace,
      credentialId: credential,
      options: {
        tls: protocol === "ftps" ? tls : "",
        pinCertificate: protocol !== "sftp" && pin,
      },
    };
    try {
      const saved = c
        ? await api<FileConnection>(`/file-connections/${c.id}`, "PUT", {
            ...input,
            version: c.version,
          })
        : await api<FileConnection>("/file-connections", "POST", input);
      onSaved(saved);
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  async function runTest() {
    if (!c) return;
    setTest({ ok: true, text: "Testing…" });
    try {
      const r = await api<ConnectionTest>(
        `/file-connections/${c.id}/test`,
        "POST",
      );
      setTest({ ok: r.ok, text: testText(r) });
    } catch (e) {
      setTest({ ok: false, text: message(e) });
    }
  }
  return (
    <Modal
      title={c ? "Edit Connection" : "New Connection"}
      onClose={() => !busy && onClose()}
      wide
    >
      <form className="fs-form" onSubmit={save}>
        <ErrorBox error={error} />
        <div className="fs-choices" role="radiogroup" aria-label="Protocol">
          {choices.map(([id, label, detail]) => (
            <button
              key={id}
              type="button"
              role="radio"
              className="fs-choice"
              aria-checked={protocol === id}
              disabled={id === "later" || (!!c && c.protocol !== id)}
              onClick={() => id !== "later" && choose(id)}
            >
              <strong>{label}</strong>
              <small>{detail}</small>
            </button>
          ))}
        </div>
        <div className="form-grid">
          <Field label="Name">
            <input
              value={name}
              autoFocus
              maxLength={120}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <Field label="Host">
            <input
              className="mono"
              value={host}
              maxLength={253}
              spellCheck={false}
              autoComplete="off"
              placeholder="transfer.example.org"
              onChange={(e) => setHost(e.target.value)}
            />
          </Field>
          <Field label="Port">
            <input
              className="mono"
              inputMode="numeric"
              value={port}
              onChange={(e) => setPort(e.target.value)}
            />
          </Field>
          {protocol === "ftps" && (
            <Field label="TLS">
              <select
                value={tls}
                onChange={(e) =>
                  choose(protocol, e.target.value as "explicit" | "implicit")
                }
              >
                <option value="explicit">Explicit (AUTH TLS)</option>
                <option value="implicit">Implicit</option>
              </select>
            </Field>
          )}
          <Field label="Base Folder" hint="Empty for the server’s root.">
            <input
              className="mono"
              value={basePath}
              placeholder="/outbound"
              onChange={(e) => setBasePath(e.target.value)}
            />
          </Field>
          <Field
            label="Workspace"
            hint="The workspace whose Credential signs in."
          >
            <select
              value={workspace}
              onChange={(e) => setWorkspace(e.target.value)}
            >
              {!workspace && <option value="">Choose a workspace</option>}
              {workspaces.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Credential"
            keepHint={credentials?.length === 0}
            hint={
              credentials && credentials.length === 0
                ? `No ${type === "ssh" ? "SSH" : "user and password"} Credentials in this workspace yet. Add one under Connections → Credentials.`
                : type === "ssh"
                  ? "An SSH Credential; its pinned host keys and allowed hosts apply."
                  : "A user and password Credential whose allowed hosts name this host."
            }
          >
            <select
              value={credential}
              disabled={!credentials?.length}
              onChange={(e) => setCredential(e.target.value)}
            >
              {credentials === null ? (
                <option value="">Loading…</option>
              ) : credentials.length === 0 ? (
                <option value="">No Credentials</option>
              ) : (
                credentials.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.name} ({type === "ssh" ? "ssh" : "password"})
                  </option>
                ))
              )}
            </select>
          </Field>
          <Field label="Reach It">
            <select value="core" onChange={() => undefined}>
              <option value="core">From Core Directly</option>
              <option value="server" disabled>
                Through a Server (Later)
              </option>
            </select>
          </Field>
        </div>
        {protocol !== "sftp" && (
          <label className="fs-check">
            <input
              type="checkbox"
              checked={pin}
              onChange={(e) => setPin(e.target.checked)}
            />
            <span>
              Pin the Server Certificate
              <HelpTip as="small" doc="fileshare">
                Refuse the connection if the certificate changes
              </HelpTip>
            </span>
          </label>
        )}
        {test && (
          <p
            className={test.ok ? "fs-callout info" : "fs-callout bad"}
            role="status"
          >
            {test.text}
          </p>
        )}
        <div className="form-actions">
          {c && (
            <Button
              busyLabel="Testing…"
              type="button"
              onClick={() => runTest()}
              disabled={test?.text === "Testing…"}
            >
              Test
            </Button>
          )}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            Save Connection
          </button>
        </div>
      </form>
    </Modal>
  );
}

/** BrowseDialog lists a connection's folders, as the caller, with a
 * download for each file. */
function BrowseDialog({
  connection,
  onClose,
}: {
  connection: FileConnection;
  onClose: () => void;
}) {
  const [path, setPath] = useState("/");
  const [listing, setListing] = useState<RemoteListing | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    let live = true;
    setListing(null);
    setError("");
    api<RemoteListing>(
      `/file-connections/${connection.id}/files?path=${encodeURIComponent(path)}`,
    )
      .then((l) => live && setListing(l))
      .catch((e) => live && setError(message(e)));
    return () => {
      live = false;
    };
  }, [connection.id, path]);
  const entries = [...(listing?.entries ?? [])].sort(
    (a, b) =>
      Number(b.type === "directory") - Number(a.type === "directory") ||
      a.name.localeCompare(b.name),
  );
  return (
    <Modal title={`Browse ${connection.name}`} onClose={onClose} wide>
      <nav className="fs-crumbs" aria-label="Folder">
        {folderCrumbs(path).map((c, i, all) => (
          <span key={c.path}>
            {i > 1 && "/ "}
            {i < all.length - 1 ? (
              <button type="button" onClick={() => setPath(c.path)}>
                {c.label}
              </button>
            ) : (
              <span className="mono">{c.label}</span>
            )}
          </span>
        ))}
      </nav>
      <ErrorBox error={error} />
      {!listing ? (
        !error && <LoadingPlaceholder label="Loading folder…" inset />
      ) : entries.length === 0 ? (
        <p className="panel-note">This folder is empty.</p>
      ) : (
        <TableWrap>
          <table aria-label={`Files on ${connection.name}`}>
            <thead>
              <tr>
                <th>Name</th>
                <th>Size</th>
                <th>Modified</th>
                <th aria-label="Actions" />
              </tr>
            </thead>
            <tbody>
              {entries.map((e) => {
                const at = joinRemote(path, e.name);
                const folder = e.type === "directory";
                return (
                  <tr key={e.name}>
                    <td>
                      {folder ? (
                        <button
                          type="button"
                          className="link-button"
                          onClick={() => setPath(at)}
                        >
                          {e.name}/
                        </button>
                      ) : (
                        e.name
                      )}
                    </td>
                    <td>{folder ? "" : bytes(e.size)}</td>
                    <td>{e.modified ? formatDateTime(e.modified) : ""}</td>
                    <td>
                      {!folder && (
                        <a
                          className="link-button"
                          href={`/api/file-connections/${connection.id}/files/download?path=${encodeURIComponent(at)}`}
                          download={e.name}
                        >
                          Download
                        </a>
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
