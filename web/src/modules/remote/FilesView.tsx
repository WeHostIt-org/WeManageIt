import { useEffect, useRef, useState, type FormEvent } from "react";
import {
  ArrowUp,
  Download,
  File as FileIcon,
  Folder,
  FolderPlus,
  RefreshCw,
  Upload,
} from "lucide-react";
import { message } from "../../lib/api";
import { formatDateTime } from "../../lib/datetime";
import { ErrorBox, TableWrap } from "../../components/ui";
import type { ConnectionState } from "../terminals/TerminalView";
import {
  blockedName,
  oddName,
  downloadHref,
  joinPath,
  listFiles,
  makeFolder,
  parentPath,
  uploadFile,
  type FileListing,
} from "./api";
import { formatBytes } from "./replay";

/** FilesView is an SFTP files session: a folder of the host, to browse,
 * download from and upload to. Names come from the host and are shown as
 * text only. Every listing and transfer is in the session's recording, and
 * every transfer in the audit log with its size and SHA-256. */
export default function FilesView({
  id,
  name,
  onState,
}: {
  id: string;
  name: string;
  onState: (state: ConnectionState, detail?: string) => void;
}) {
  const [list, setList] = useState<FileListing | null>(null),
    [path, setPath] = useState(""),
    [goTo, setGoTo] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false),
    [newFolder, setNewFolder] = useState<string | null>(null);
  const upload = useRef<HTMLInputElement>(null);

  async function open(to: string) {
    setBusy(true);
    try {
      const l = await listFiles(id, to);
      setList(l);
      setPath(l.path);
      setGoTo(l.path);
      setError("");
      onState("connected");
    } catch (e) {
      const text = message(e);
      setError(text);
      // A session that is gone ends the pane.
      if (/not found|ended/i.test(text)) onState("ended", text);
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void open("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);

  async function send(files: FileList | null) {
    if (!files?.length || !list) return;
    for (const file of Array.from(files)) {
      if (oddName(file.name)) {
        setError(
          `Names that end in a dot or a space, or hold a ":", cannot be transferred: ${file.name}.`,
        );
        continue;
      }
      if (blockedName(file.name, list.blocked)) {
        setError(`An access policy blocks files like ${file.name}.`);
        continue;
      }
      if (file.size > list.limitMb * 1024 * 1024) {
        setError(`${file.name} is larger than the ${list.limitMb} MB limit.`);
        continue;
      }
      try {
        const r = await uploadFile(id, joinPath(path, file.name), file);
        setNotice(
          `Uploaded ${file.name}: ${formatBytes(r.bytes)}, SHA-256 ${r.sha256.slice(0, 16)}…`,
        );
      } catch (e) {
        setError(message(e));
      }
    }
    if (upload.current) upload.current.value = "";
    void open(path);
  }

  async function makeIt(e: FormEvent) {
    e.preventDefault();
    const n = (newFolder ?? "").trim();
    if (!n || n.includes("/")) {
      setError("Enter a folder name without slashes.");
      return;
    }
    try {
      await makeFolder(id, joinPath(path, n));
      setNewFolder(null);
      void open(path);
    } catch (err) {
      setError(message(err));
    }
  }

  return (
    <div className="remote-files" aria-label={"Files on " + name}>
      <form
        className="remote-files-bar"
        onSubmit={(e) => {
          e.preventDefault();
          void open(goTo);
        }}
      >
        <button
          type="button"
          onClick={() => void open(parentPath(path))}
          disabled={busy || path === "/"}
          aria-label="Up One Folder"
        >
          <ArrowUp size={16} aria-hidden="true" />
          Up
        </button>
        <label className="remote-files-path">
          <span className="sr-only">Folder</span>
          <input
            value={goTo}
            onChange={(e) => setGoTo(e.target.value)}
            spellCheck={false}
            autoComplete="off"
            maxLength={4096}
          />
        </label>
        <button type="submit" disabled={busy}>
          Go
        </button>
        <button
          type="button"
          onClick={() => void open(path)}
          disabled={busy}
          aria-label="Refresh Folder"
        >
          <RefreshCw size={16} aria-hidden="true" />
        </button>
        {list?.transfer && (
          <>
            <button
              type="button"
              onClick={() => upload.current?.click()}
              disabled={busy}
            >
              <Upload size={16} aria-hidden="true" />
              Upload
            </button>
            <input
              ref={upload}
              type="file"
              multiple
              hidden
              onChange={(e) => void send(e.target.files)}
            />
            <button
              type="button"
              onClick={() => setNewFolder("")}
              disabled={busy}
            >
              <FolderPlus size={16} aria-hidden="true" />
              New Folder
            </button>
          </>
        )}
      </form>
      {newFolder !== null && (
        <form className="remote-files-bar" onSubmit={makeIt}>
          <label className="remote-files-path">
            <span className="sr-only">New Folder Name</span>
            <input
              autoFocus
              value={newFolder}
              maxLength={255}
              onChange={(e) => setNewFolder(e.target.value)}
              placeholder="Folder name"
            />
          </label>
          <button type="submit" className="primary">
            Make Folder
          </button>
          <button type="button" onClick={() => setNewFolder(null)}>
            Cancel
          </button>
        </form>
      )}
      <ErrorBox error={error} />
      {notice && (
        <p className="muted" role="status">
          {notice}
        </p>
      )}
      {list && (
        <p className="muted">
          {list.transfer
            ? `Files up to ${list.limitMb} MB move both ways.` +
              (list.blocked.length
                ? ` Blocked: ${list.blocked.map((b) => "." + b).join(", ")}.`
                : "") +
              (list.scanned ? " Downloads are scanned for malware first." : "")
            : "Browse only: no access policy allows file transfer here."}
        </p>
      )}
      {list && (
        <TableWrap label={"Folder " + list.path}>
          <table className="remote-table remote-files-table">
            <thead>
              <tr>
                <th scope="col">Name</th>
                <th scope="col">Size</th>
                <th scope="col">Modified</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {list.entries.length === 0 && (
                <tr>
                  <td colSpan={4} className="muted">
                    This folder is empty.
                  </td>
                </tr>
              )}
              {list.entries.map((e) => (
                <tr key={e.path}>
                  <td>
                    {e.dir ? (
                      <button
                        className="link-button remote-file-name"
                        onClick={() => void open(e.path)}
                      >
                        <Folder size={16} aria-hidden="true" />
                        {e.name}
                      </button>
                    ) : (
                      <span className="remote-file-name">
                        <FileIcon size={16} aria-hidden="true" />
                        {e.name}
                      </span>
                    )}
                    <small className="remote-sub">{e.mode}</small>
                  </td>
                  <td>{e.dir ? "Folder" : formatBytes(e.size)}</td>
                  <td>
                    <time dateTime={e.modified}>
                      {formatDateTime(e.modified)}
                    </time>
                  </td>
                  <td className="remote-actions">
                    {!e.dir &&
                      list.transfer &&
                      !blockedName(e.name, list.blocked) &&
                      !oddName(e.name) &&
                      e.size <= list.limitMb * 1024 * 1024 && (
                        <a
                          className="button"
                          href={downloadHref(id, e.path)}
                          download
                          aria-label={"Download " + e.name}
                        >
                          <Download size={16} aria-hidden="true" />
                          Download
                        </a>
                      )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      {list?.truncated && (
        <p className="muted">
          Showing the first 1,000 entries. Enter a path to go deeper.
        </p>
      )}
    </div>
  );
}
