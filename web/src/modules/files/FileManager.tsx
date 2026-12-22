import { LoadingPlaceholder } from "../../components/Skeleton";
import ActionGroup, { DangerGroup } from "../../components/ActionGroup";
import { TargetScope } from "../../components/ConfirmDialog";
import { Button } from "../../components/Button";
import { useEffect, useRef, useState, type DragEvent } from "react";
import {
  Download,
  File,
  FilePen,
  FilePlus,
  Folder,
  FolderInput,
  FolderPlus,
  Link2,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  TextCursorInput,
  Trash2,
  Upload,
} from "lucide-react";
import { message, type HostEntry, type HostListing } from "../../lib/api";
import { Badge, ErrorBox, TableWrap } from "../../components/ui";
import { bytes } from "../../components/workspace";
import {
  changeFile,
  conflict,
  downloadURL,
  fileBlob,
  fileSettings,
  listFolder,
  listSSHServers,
  save,
  saveLink,
  setFileChanges,
  uploadFile,
  writeFile,
  type FileSettings,
  type Route,
  type SSHServer,
} from "./api";
import { ConfirmDialog, DeleteDialog, EditDialog, NameDialog } from "./dialogs";
import {
  crumbs,
  editable,
  joinPath,
  maxUpload,
  nameProblem,
  resolvePath,
  tooLarge,
} from "./paths";
import "./files.css";
import { poll } from "../../lib/poll";
import { targetTitle } from "../../lib/target";
import { formatDateTime } from "../../lib/datetime";

type Dialog =
  | { kind: "folder" }
  | { kind: "file" }
  | { kind: "rename"; entry: HostEntry }
  | { kind: "move"; items: HostEntry[] }
  | { kind: "delete"; items: HostEntry[] }
  | { kind: "edit"; path: string }
  | { kind: "allow" };

const pollMs = 15_000;
const routeKey = (r: Route) =>
  r.kind === "agent" ? "agent:" + r.environment : "sftp:" + r.server;
const plural = (n: number, one: string) => `${n} ${one}${n === 1 ? "" : "s"}`;

/** FileManager browses, downloads and changes a server's files over one of
 * two routes: the agent (environment, needing Host Management, and Allow
 * File Changes for changes), or SFTP through an SSH Server. On an agent
 * server, SSH Servers linked to it are offered as a second route. */
export default function FileManager({
  environment,
  environmentName,
  server,
}: {
  environment?: string;
  environmentName?: string;
  server?: SSHServer;
}) {
  const [route, setRoute] = useState<Route>(
      environment
        ? { kind: "agent", environment }
        : { kind: "sftp", server: server!.id },
    ),
    [path, setPath] = useState(server?.startPath || "/"),
    [listing, setListing] = useState<HostListing | null>(null),
    [linked, setLinked] = useState<SSHServer[]>([]),
    [settings, setSettings] = useState<FileSettings | null>(null),
    [selected, setSelected] = useState<Set<string>>(new Set()),
    [dialog, setDialog] = useState<Dialog | null>(null),
    [replace, setReplace] = useState<{
      name: string;
      resolve: (yes: boolean) => void;
    } | null>(null),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(""),
    [loading, setLoading] = useState(false),
    [dragging, setDragging] = useState(false),
    [allowError, setAllowError] = useState(""),
    [allowBusy, setAllowBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  // Responses for an earlier route or folder are discarded.
  const view = useRef(0);
  const agent = route.kind === "agent";
  const servers = server ? [server] : linked;
  const sftp =
    route.kind === "sftp" ? servers.find((s) => s.id === route.server) : null;
  const serverName = agent ? environmentName : sftp?.name;
  const browsable = !agent || !settings || settings.hostManagement;
  const canChange = !agent || !!settings?.allowChanges;
  const dropHint = agent
    ? "Drop files here to upload"
    : "Drop files here to upload, up to 64 MiB each";
  const routeLabel = agent
    ? "Via Agent" + (environmentName ? " · " + environmentName : "")
    : "Via SFTP" +
      (sftp
        ? ` · ${sftp.name} (${sftp.host}${sftp.port === 22 ? "" : ":" + sftp.port})`
        : "");

  async function load() {
    const id = view.current;
    setLoading(true);
    try {
      const [result] = await Promise.all([
        listFolder(route, path),
        environment &&
          listSSHServers(environment)
            .then((l) => id === view.current && setLinked(l))
            .catch(() => {}),
        environment &&
          fileSettings(environment)
            .then((s) => id === view.current && setSettings(s))
            .catch(() => {}),
      ]);
      if (id !== view.current) return;
      setListing(result);
      // Selections of items that are gone are dropped.
      setSelected((old) => {
        const names = new Set(result.entries.map((e) => e.name));
        const kept = [...old].filter((n) => names.has(n));
        return kept.length === old.size ? old : new Set(kept);
      });
    } catch (e) {
      if (id === view.current) setError(message(e));
    } finally {
      if (id === view.current) setLoading(false);
    }
  }
  const latest = useRef(load);
  latest.current = load;
  // A refresh clears an earlier error; a failed one shows its own.
  const refresh = () => {
    setError("");
    return latest.current();
  };
  useEffect(() => {
    view.current++;
    setListing(null);
    setSelected(new Set());
    setError("");
    setNotice("");
    void latest.current();
  }, [routeKey(route), path]);
  // The listing refreshes while the tab is visible, and when it is shown.
  useEffect(() => poll(() => void latest.current(), pollMs), []);

  function switchRoute(id: string) {
    if (!id) {
      if (environment) setRoute({ kind: "agent", environment });
      setPath("/");
      return;
    }
    const s = servers.find((s) => s.id === id);
    setRoute({ kind: "sftp", server: id });
    setPath(s?.startPath || "/");
  }
  // close leaves a dialog that has already been replaced by another, such
  // as New File opening the editor.
  const close = (which: Dialog) => () =>
    setDialog((d) => (d === which ? null : d));

  const entries = listing?.entries ?? [];
  const folder = listing?.path ?? path;
  const chosen = entries.filter((e) => selected.has(e.name));
  function toggle(name: string) {
    setSelected((old) => {
      const next = new Set(old);
      if (!next.delete(name)) next.add(name);
      return next;
    });
  }

  async function download(e: HostEntry) {
    const at = joinPath(folder, e.name);
    if (!agent && e.size > maxUpload)
      throw new Error(
        `${e.name} is larger than 64 MiB, the most SFTP downloads.`,
      );
    // Over the agent's file channel a large file streams straight to disk.
    if (agent && e.size > maxUpload)
      return saveLink(downloadURL(route, at), e.name);
    save(await fileBlob(route, at), e.name);
  }
  async function downloadOne(e: HostEntry) {
    setError("");
    setNotice("");
    try {
      await download(e);
    } catch (err) {
      setError(message(err));
    }
  }
  async function downloadSelected() {
    setError("");
    setNotice("");
    const problems: string[] = [];
    const folders = chosen.filter((e) => e.type === "directory");
    for (const e of chosen.filter((e) => e.type !== "directory")) {
      setBusy(`Downloading ${e.name}…`);
      try {
        await download(e);
      } catch (err) {
        problems.push(message(err));
      }
    }
    setBusy("");
    if (folders.length)
      setNotice(
        `Skipped ${plural(folders.length, "folder")} (${folders.map((f) => f.name).join(", ")}): download files one at a time.`,
      );
    setError(problems.join("\n"));
  }

  const askReplace = (name: string) =>
    new Promise<boolean>((resolve) => setReplace({ name, resolve }));
  async function upload(list: File[]) {
    if (!canChange || !list.length) return;
    setError("");
    setNotice("");
    // Over the agent there is no limit; agents that predate the file
    // channel answer for themselves.
    const big = agent ? [] : tooLarge(list),
      problems: string[] = [];
    if (big.length)
      problems.push(
        `${big.join(", ")} ${big.length === 1 ? "is" : "are"} larger than 64 MiB, the upload limit, so ${big.length === 1 ? "it was" : "they were"} not uploaded.`,
      );
    const r = route,
      at = folder;
    let done = 0;
    for (const f of list.filter((f) => !big.includes(f.name))) {
      setBusy(`Uploading ${f.name}…`);
      const target = joinPath(at, f.name);
      try {
        await uploadFile(r, target, f, { create: true });
        done++;
      } catch (e) {
        if (!conflict(e)) {
          problems.push(`${f.name}: ${message(e)}`);
          continue;
        }
        if (!(await askReplace(f.name))) continue;
        try {
          setBusy(`Replacing ${f.name}…`);
          await uploadFile(r, target, f);
          done++;
        } catch (e2) {
          problems.push(`${f.name}: ${message(e2)}`);
        }
      }
    }
    setBusy("");
    if (input.current) input.current.value = "";
    if (done) setNotice(`Uploaded ${plural(done, "file")} to ${at}.`);
    await latest.current();
    setError(problems.join("\n"));
  }
  function drop(e: DragEvent) {
    e.preventDefault();
    setDragging(false);
    if (canChange) void upload(Array.from(e.dataTransfer.files));
  }
  function dragOver(e: DragEvent) {
    if (!canChange || !e.dataTransfer.types.includes("Files")) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = "copy";
    setDragging(true);
  }

  // each runs a change for several items, then refreshes; it fails with
  // every item's problem.
  async function each(items: HostEntry[], run: (e: HostEntry) => unknown) {
    const problems: string[] = [];
    for (const e of items) {
      try {
        await run(e);
      } catch (err) {
        problems.push(`${e.name}: ${message(err)}`);
      }
    }
    setSelected(new Set());
    await latest.current();
    if (problems.length) throw new Error(problems.join("\n"));
  }

  async function allowChanges(on: boolean) {
    if (!environment) return;
    setAllowBusy(true);
    setAllowError("");
    setError("");
    try {
      setSettings(await setFileChanges(environment, on));
      setDialog(null);
    } catch (e) {
      if (on) setAllowError(message(e));
      else setError(message(e));
    } finally {
      setAllowBusy(false);
    }
  }

  const all = entries.length > 0 && chosen.length === entries.length;
  const trail = crumbs(folder);
  // replaced is the file an upload would overwrite.
  const replaced = {
    kind: "File",
    names: [replace?.name ?? ""],
    within: folder,
    on: serverName,
  };
  return (
    <section className="file-manager" aria-label="Files">
      <div className="file-head">
        {environment ? (
          <>
            <button
              type="button"
              className="file-route"
              aria-pressed={agent}
              onClick={() => !agent && switchRoute("")}
            >
              <Badge tone={agent ? "good" : "neutral"}>Via Agent</Badge>
            </button>
            <span className="muted">or</span>
            <select
              aria-label="SFTP Route"
              value={route.kind === "sftp" ? route.server : ""}
              onChange={(e) => switchRoute(e.target.value)}
              disabled={!servers.length}
            >
              <option value="">
                {servers.length
                  ? "SFTP Through an SSH Server…"
                  : "No SSH Servers Linked"}
              </option>
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  SFTP · {s.name}
                </option>
              ))}
            </select>
          </>
        ) : (
          <Badge tone="good">Via SFTP</Badge>
        )}
        <span className="file-spacer" />
        {canChange && browsable && (
          <>
            <input
              ref={input}
              type="file"
              multiple
              hidden
              aria-label="Files to upload"
              onChange={(e) => void upload(Array.from(e.target.files ?? []))}
            />
            <button
              type="button"
              disabled={!!busy}
              onClick={() => input.current?.click()}
            >
              <Upload size={16} aria-hidden="true" />
              Upload
            </button>
            <button
              type="button"
              disabled={!!busy}
              onClick={() => setDialog({ kind: "folder" })}
            >
              <FolderPlus size={16} aria-hidden="true" />
              New Folder
            </button>
            <button
              type="button"
              disabled={!!busy}
              onClick={() => setDialog({ kind: "file" })}
            >
              <FilePlus size={16} aria-hidden="true" />
              New File
            </button>
          </>
        )}
        <button
          type="button"
          className="icon-button"
          aria-label="Refresh files"
          title="Refresh"
          disabled={loading}
          onClick={() => void refresh()}
        >
          <RefreshCw size={16} className={loading ? "spin" : ""} />
        </button>
      </div>
      {agent && settings && !settings.hostManagement && (
        <p className="notice" role="note">
          Host Management is off for this Server, so its files can&rsquo;t be
          browsed over the agent.
          {servers.length > 0 && " Choose an SSH Server to browse over SFTP."}
        </p>
      )}
      {agent && settings?.hostManagement && (
        <div className="file-changes" role="note">
          {settings.allowChanges ? (
            <ShieldAlert size={18} aria-hidden="true" />
          ) : (
            <ShieldCheck size={18} aria-hidden="true" />
          )}
          <p>
            {settings.allowChanges
              ? `File changes are allowed${settings.updatedBy ? ` (turned on by ${settings.updatedBy})` : ""}. Uploads, edits, renames and deletes are recorded in Activity.`
              : "Browsing and downloads only. Allow File Changes to upload, edit, rename and delete files on this Server."}
          </p>
          {settings.allowChanges ? (
            <Button
              busyLabel="Stopping…"
              type="button"
              disabled={allowBusy}
              onClick={() => allowChanges(false)}
            >
              Stop File Changes
            </Button>
          ) : (
            <button
              type="button"
              className="primary"
              onClick={() => {
                setAllowError("");
                setDialog({ kind: "allow" });
              }}
            >
              Allow File Changes
            </button>
          )}
        </div>
      )}
      <ErrorBox error={browsable ? error : ""} />
      {notice && (
        <p className="success" role="status">
          {notice}
        </p>
      )}
      {busy && (
        <p className="muted" role="status">
          {busy}
        </p>
      )}
      {browsable && (
        <>
          {/* The server and folder stay in view while a long list scrolls,
              with what the selection can do. */}
          <div className="file-context">
            <div className="file-place">
              {serverName && (
                <strong className="file-server" title={serverName}>
                  {serverName}
                </strong>
              )}
              <nav className="file-crumbs mono" aria-label="Folder">
                <ol>
                  {trail.map((c, i) => (
                    <li key={c.path}>
                      <button
                        type="button"
                        aria-current={
                          i === trail.length - 1 ? "location" : undefined
                        }
                        title={c.name}
                        onClick={() => setPath(c.path)}
                      >
                        {c.name}
                      </button>
                    </li>
                  ))}
                </ol>
              </nav>
            </div>
            {chosen.length > 0 && (
              <div
                className="file-selection"
                role="region"
                aria-label="Selection"
              >
                <strong>{chosen.length} selected</strong>
                <button
                  type="button"
                  disabled={!!busy}
                  onClick={() => void downloadSelected()}
                >
                  <Download size={16} aria-hidden="true" />
                  Download
                </button>
                {canChange && (
                  <>
                    <button
                      type="button"
                      disabled={!!busy}
                      onClick={() => setDialog({ kind: "move", items: chosen })}
                    >
                      <FolderInput size={16} aria-hidden="true" />
                      Move
                    </button>
                    <DangerGroup>
                      <button
                        type="button"
                        className="danger"
                        disabled={!!busy}
                        onClick={() =>
                          setDialog({ kind: "delete", items: chosen })
                        }
                      >
                        <Trash2 size={16} aria-hidden="true" />
                        Delete
                      </button>
                    </DangerGroup>
                  </>
                )}
                <span className="file-spacer" />
                {canChange && <small className="muted">{dropHint}</small>}
              </div>
            )}
          </div>
          {listing?.truncated && (
            <p className="notice" role="note">
              Showing the first {entries.length} entries.
            </p>
          )}
          <TableWrap
            className={"file-drop" + (dragging ? " dragging" : "")}
            workPane="least"
            label={"Files in " + folder}
            onDragOver={dragOver}
            onDragLeave={() => setDragging(false)}
            onDrop={drop}
          >
            <table aria-label={"Files in " + folder}>
              <thead>
                <tr>
                  <th className="file-check">
                    <input
                      type="checkbox"
                      aria-label="Select all"
                      checked={all}
                      disabled={!entries.length}
                      onChange={() =>
                        setSelected(
                          all ? new Set() : new Set(entries.map((e) => e.name)),
                        )
                      }
                    />
                  </th>
                  <th>NAME</th>
                  <th>SIZE</th>
                  <th>MODIFIED</th>
                  <th>MODE</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {entries.map((e) => (
                  <tr
                    key={e.name}
                    className={selected.has(e.name) ? "selected" : ""}
                  >
                    <td className="file-check">
                      <input
                        type="checkbox"
                        aria-label={"Select " + e.name}
                        checked={selected.has(e.name)}
                        onChange={() => toggle(e.name)}
                      />
                    </td>
                    <td>
                      {e.type === "directory" ? (
                        <button
                          type="button"
                          className="host-entry"
                          onClick={() => setPath(joinPath(folder, e.name))}
                        >
                          <Folder size={16} aria-hidden="true" />
                          {e.name}
                        </button>
                      ) : (
                        <span className="host-entry">
                          {e.type === "symlink" ? (
                            <Link2 size={16} aria-hidden="true" />
                          ) : (
                            <File size={16} aria-hidden="true" />
                          )}
                          {e.name}
                          {e.type === "symlink" && e.target && (
                            <small className="mono">→ {e.target}</small>
                          )}
                        </span>
                      )}
                    </td>
                    <td>{e.type === "file" ? bytes(e.size) : "—"}</td>
                    <td>{e.modified ? formatDateTime(e.modified) : "—"}</td>
                    <td className="mono">{e.mode}</td>
                    <td className="file-actions">
                      <ActionGroup
                        target={e.name}
                        main={[
                          ...(e.type === "file" || e.type === "symlink"
                            ? [
                                {
                                  label: "Download",
                                  icon: Download,
                                  onSelect: () => downloadOne(e),
                                },
                              ]
                            : []),
                          ...(canChange && editable(e)
                            ? [
                                {
                                  label: "Edit",
                                  icon: FilePen,
                                  onSelect: () =>
                                    setDialog({
                                      kind: "edit",
                                      path: joinPath(folder, e.name),
                                    }),
                                },
                              ]
                            : []),
                        ]}
                        more={
                          canChange
                            ? [
                                {
                                  label: "Rename",
                                  icon: TextCursorInput,
                                  onSelect: () =>
                                    setDialog({ kind: "rename", entry: e }),
                                },
                                {
                                  label: "Move",
                                  icon: FolderInput,
                                  onSelect: () =>
                                    setDialog({ kind: "move", items: [e] }),
                                },
                                {
                                  label: "Delete",
                                  icon: Trash2,
                                  danger: true,
                                  onSelect: () =>
                                    setDialog({ kind: "delete", items: [e] }),
                                },
                              ]
                            : []
                        }
                      />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
            {listing && entries.length === 0 && (
              <p className="muted host-empty">This folder is empty.</p>
            )}
            {!listing && !error && (
              <LoadingPlaceholder
                label="Loading files…"
                headers={false}
                columns={5}
                rows={4}
                inset
              />
            )}
          </TableWrap>
          {canChange && chosen.length === 0 && (
            <p className="muted small file-hint">{dropHint}</p>
          )}
        </>
      )}

      {dialog?.kind === "folder" && (
        <NameDialog
          title="New Folder"
          label="Folder Name"
          hint={"Created in " + folder}
          action="Create Folder"
          check={nameProblem}
          submit={async (name) => {
            await changeFile(route, {
              action: "mkdir",
              path: joinPath(folder, name),
            });
            await latest.current();
          }}
          onClose={close(dialog)}
        />
      )}
      {dialog?.kind === "file" && (
        <NameDialog
          title="New File"
          label="File Name"
          hint={"Created empty in " + folder + ", then opened to edit"}
          action="Create File"
          check={nameProblem}
          submit={async (name) => {
            const p = joinPath(folder, name);
            await writeFile(route, p, new Blob([]), { create: true });
            await latest.current();
            setDialog({ kind: "edit", path: p });
          }}
          onClose={close(dialog)}
        />
      )}
      {dialog?.kind === "rename" && (
        <NameDialog
          title={"Rename " + dialog.entry.name}
          label="New Name"
          hint={"Stays in " + folder}
          initial={dialog.entry.name}
          action="Rename"
          check={nameProblem}
          submit={async (name) => {
            if (name === dialog.entry.name) return;
            await changeFile(route, {
              action: "rename",
              path: joinPath(folder, dialog.entry.name),
              target: joinPath(folder, name),
            });
            await latest.current();
          }}
          onClose={close(dialog)}
        />
      )}
      {dialog?.kind === "move" && (
        <NameDialog
          title={`Move ${plural(dialog.items.length, "Item")}`}
          label="Target Folder"
          hint="An absolute path, or a path from this folder. Items keep their names."
          initial={folder}
          action="Move"
          check={(v) =>
            resolvePath(v, folder) === folder
              ? "Choose a different folder."
              : ""
          }
          submit={(v) => {
            const target = resolvePath(v, folder);
            return each(dialog.items, (e) =>
              changeFile(route, {
                action: "rename",
                path: joinPath(folder, e.name),
                target: joinPath(target, e.name),
              }),
            );
          }}
          onClose={close(dialog)}
        />
      )}
      {dialog?.kind === "delete" && (
        <DeleteDialog
          items={dialog.items}
          folder={folder}
          server={serverName}
          submit={() =>
            each(dialog.items, (e) =>
              changeFile(route, {
                action: "delete",
                path: joinPath(folder, e.name),
                recursive: e.type === "directory",
              }),
            )
          }
          onClose={close(dialog)}
        />
      )}
      {dialog?.kind === "edit" && (
        <EditDialog
          key={dialog.path}
          route={route}
          path={dialog.path}
          routeLabel={routeLabel}
          onSaved={() => void latest.current()}
          onClose={close(dialog)}
        />
      )}
      {dialog?.kind === "allow" && (
        <ConfirmDialog
          title="Allow File Changes?"
          action={allowBusy ? "Allowing…" : "Allow File Changes"}
          busy={allowBusy}
          error={allowError}
          onConfirm={() => void allowChanges(true)}
          onClose={close(dialog)}
        >
          <p>
            Administrators will be able to upload, edit, rename and delete files
            on this Server through its agent, with the agent&rsquo;s
            permissions. Every change is recorded in Activity. You&rsquo;ll be
            asked to confirm it&rsquo;s you.
          </p>
        </ConfirmDialog>
      )}
      {replace && (
        <ConfirmDialog
          title={targetTitle("Replace", replaced)}
          action="Replace"
          danger
          onConfirm={() => {
            replace.resolve(true);
            setReplace(null);
          }}
          onClose={() => {
            replace.resolve(false);
            setReplace(null);
          }}
        >
          <TargetScope target={replaced} />
          <p>
            A file named <code>{replace.name}</code> already exists in{" "}
            <code>{folder}</code>. Replacing it overwrites its content; it keeps
            its mode and owner.
          </p>
        </ConfirmDialog>
      )}
    </section>
  );
}
