import { LoadingPlaceholder } from "../components/Skeleton";
// A public link's page at /s/<token>, opened without signing in, after
// the approved mockups (docs/design/file-sharing/link.html,
// link-dropbox.html, link-password.html): a folder to browse and
// download, one file, a drop box, or the password first.
import { useCallback, useEffect, useRef, useState } from "react";
import { File as FileIcon, Folder } from "lucide-react";
import { ErrorBox, Field, TableWrap } from "../components/ui";
import { message } from "../lib/api";
import { Status, bytes } from "../components/workspace";
import { crumbs, joinPath, parentPath } from "../modules/files/paths";
import {
  attemptsText,
  downloadsLeftText,
  expiryText,
  linkPageTitle,
  sizeText,
  type LinkInfo,
} from "../modules/fileshare/model";
import { call, Failure, linkUpload, type Entry } from "./api";
import {
  AccessibilityButton,
  HelpButton,
} from "../components/AccessibilityPanel";
import "../modules/fileshare/fileshare.css";
import { HelpTip } from "../components/HelpTip";

const day = (at: string) => expiryText(at);

// The folder open in a folder link lives in ?path=, so Back works.
const readPath = () => new URLSearchParams(location.search).get("path") || "/";

export default function LinkPage({ token }: { token: string }) {
  const root = "/s/" + encodeURIComponent(token);
  const [info, setInfo] = useState<LinkInfo | null>(null);
  const [gone, setGone] = useState(false);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setInfo(await call<LinkInfo>("/info", "GET", undefined, root));
      setError("");
    } catch (e) {
      if ((e as Failure).status === 404) setGone(true);
      else setError(message(e));
    }
  }, [root]);
  useEffect(() => {
    void load();
  }, [load]);
  useEffect(() => {
    document.title = info
      ? linkPageTitle(info.label, info.title)
      : gone
        ? "Link Not Available"
        : "File Share";
  }, [info, gone]);
  if (gone || info?.state === "unavailable" || info?.state === "expired")
    return (
      <Card title={info?.title}>
        <h1>Link Not Available</h1>
        <p className="muted">
          {info?.state === "unavailable"
            ? `The person who shared this link can no longer share these files. Ask ${info.sharedBy || "them"} for a new link.`
            : "This link has expired, was revoked, or never existed. Ask the person who shared it for a new one."}
        </p>
      </Card>
    );
  if (!info)
    return (
      <Card>
        <ErrorBox error={error} />
        {!error && <LoadingPlaceholder label="Loading…" inset />}
      </Card>
    );
  if (info.protected && !info.unlocked)
    return <Password info={info} root={root} onOpen={load} />;
  if (info.kind === "dropbox") return <DropBox info={info} token={token} />;
  return <Files info={info} token={token} root={root} onChange={load} />;
}

function Logo({ title }: { title?: string }) {
  return (
    <span className="fs-logo">
      <i aria-hidden="true" />
      {title || "File Share"}
    </span>
  );
}

/** Tools are the Help switch and the Accessibility panel, in the header. */
function Tools() {
  return (
    <span className="fs-tools">
      <HelpButton />
      <AccessibilityButton />
    </span>
  );
}

/** Card is the centred card of the password and drop-box pages. */
function Card({
  title,
  wide = false,
  children,
}: {
  title?: string;
  wide?: boolean;
  children: React.ReactNode;
}) {
  return (
    <div className="fs-portal">
      <main className={wide ? "fs-signin fs-wide" : "fs-signin"}>
        <span
          className="fs-portal-top"
          style={{ border: 0, padding: 0, background: "none" }}
        >
          <Logo title={title} />
          <Tools />
        </span>
        {children}
      </main>
    </div>
  );
}

function Password({
  info,
  root,
  onOpen,
}: {
  info: LinkInfo;
  root: string;
  onOpen: () => Promise<void>;
}) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [locked, setLocked] = useState(info.state === "locked");
  const [busy, setBusy] = useState(false);
  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await call("/unlock", "POST", { password }, root);
      await onOpen();
    } catch (x) {
      const f = x as Failure;
      if (f.status === 423) setLocked(true);
      else if (f.status === 403 && typeof f.body.attemptsLeft === "number")
        setError(attemptsText(f.body.attemptsLeft));
      else setError(message(f));
      setBusy(false);
    }
  }
  return (
    <Card title={info.title}>
      <form className="fs-form" onSubmit={submit} aria-labelledby="fs-pw">
        <h1 id="fs-pw">Password Needed</h1>
        <p className="muted">
          {info.sharedBy || "Someone"} shared “{info.label}” with a password.
        </p>
        <Field label="Password">
          <input
            type="password"
            value={password}
            autoFocus
            autoComplete="off"
            disabled={locked}
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        {locked ? (
          <p className="detail fs-error">
            This link is locked for 15 minutes after too many wrong passwords.
            Try again later.
          </p>
        ) : (
          error && <p className="detail fs-error">{error}</p>
        )}
        <button className="primary" disabled={busy || locked || !password}>
          Open
        </button>
        <p className="detail muted">Link expires {day(info.expiresAt)}.</p>
      </form>
    </Card>
  );
}

type Job = {
  id: number;
  file: File;
  sent: number;
  state: "sending" | "done" | "failed";
  name?: string;
  message?: string;
  abort?: AbortController;
};

/** useUploads sends files through the link, one list for the page. */
function useUploads(
  token: string,
  info: LinkInfo,
  onDone: () => void = () => undefined,
) {
  const [jobs, setJobs] = useState<Job[]>([]);
  const next = useRef(1);
  const update = (id: number, change: Partial<Job>) =>
    setJobs((l) => l.map((j) => (j.id === id ? { ...j, ...change } : j)));
  function add(files: FileList | File[], folder: string, name = "") {
    const list: Job[] = [...files].map((file) => ({
      id: next.current++,
      file,
      sent: 0,
      state: "sending",
    }));
    setJobs((l) => [...list, ...l]);
    for (const job of list) {
      if (info.maxUploadBytes && job.file.size > info.maxUploadBytes) {
        update(job.id, {
          state: "failed",
          message: `Larger than the ${sizeText(info.maxUploadBytes)} limit`,
        });
        continue;
      }
      const abort = new AbortController();
      update(job.id, { abort });
      linkUpload(token, joinPath(folder, job.file.name), job.file, {
        name: name.trim(),
        signal: abort.signal,
        progress: (sent) => update(job.id, { sent }),
      })
        .then((entry) => {
          update(job.id, {
            state: "done",
            sent: job.file.size,
            name: entry.name,
          });
          onDone();
        })
        .catch((e) => update(job.id, { state: "failed", message: message(e) }));
    }
  }
  return { jobs, add };
}

function Progress({ jobs }: { jobs: Job[] }) {
  if (!jobs.length) return null;
  return (
    <div className="fs-progress" aria-label="Uploads">
      {jobs.map((j) => {
        const pct = j.file.size ? Math.round((j.sent / j.file.size) * 100) : 0;
        return (
          <div key={j.id} className="fs-progress-item">
            <span>{j.file.name}</span>
            {j.state === "done" ? (
              <Status tone="good">
                Uploaded
                {j.name && j.name !== j.file.name ? ` As ${j.name}` : ""}
              </Status>
            ) : j.state === "failed" ? (
              <Status tone="bad">{j.message}</Status>
            ) : (
              <span className="fs-actions">
                <span className="detail">
                  {bytes(j.sent)} of {bytes(j.file.size)}
                </span>
                <button
                  className="link-button"
                  onClick={() => j.abort?.abort()}
                >
                  Cancel
                </button>
              </span>
            )}
            <div
              className="fs-meter"
              role="progressbar"
              aria-label={`Uploading ${j.file.name}`}
              aria-valuenow={j.state === "done" ? 100 : pct}
              aria-valuemin={0}
              aria-valuemax={100}
            >
              <i style={{ width: (j.state === "done" ? 100 : pct) + "%" }} />
            </div>
          </div>
        );
      })}
    </div>
  );
}

function DropBox({ info, token }: { info: LinkInfo; token: string }) {
  const [name, setName] = useState("");
  const [dragging, setDragging] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const { jobs, add } = useUploads(token, info);
  return (
    <Card title={info.title} wide>
      <h1>{info.label}</h1>
      {info.message && (
        <p>
          {info.message}
          {info.sharedBy && ` — ${info.sharedBy}`}
        </p>
      )}
      <div
        className={dragging ? "fs-dropzone fs-drop" : "fs-dropzone"}
        onDragOver={(e) => {
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          e.preventDefault();
          setDragging(false);
          add(e.dataTransfer.files, "/", name);
        }}
      >
        <strong>Drop Files Here</strong>
        <span className="muted detail">or</span>
        <button className="primary" onClick={() => picker.current?.click()}>
          Choose Files
        </button>
        <span className="muted detail">
          {info.maxUploadBytes
            ? `Up to ${sizeText(info.maxUploadBytes)} per file · you can’t see other people’s files`
            : "You can’t see other people’s files"}
        </span>
        <input
          ref={picker}
          type="file"
          multiple
          hidden
          onChange={(e) => {
            if (e.target.files) add(e.target.files, "/", name);
            e.target.value = "";
          }}
        />
      </div>
      <Field label="Your Name or Company (Optional)">
        <input
          value={name}
          maxLength={80}
          autoComplete="organization"
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <Progress jobs={jobs} />
      <HelpTip doc="fileshare" className="detail muted">
        A file with the same name as one already there is saved as “name (2)”.
      </HelpTip>
      <p className="detail muted">
        This drop box closes {day(info.expiresAt)}.
      </p>
    </Card>
  );
}

function Files({
  info,
  token,
  root,
  onChange,
}: {
  info: LinkInfo;
  token: string;
  root: string;
  onChange: () => Promise<void>;
}) {
  const [path, setPath] = useState(readPath);
  const [entries, setEntries] = useState<Entry[] | null>(null);
  const [error, setError] = useState("");
  const [dragging, setDragging] = useState(false);
  const picker = useRef<HTMLInputElement>(null);
  const folder = info.target === "folder";
  const list = useCallback(async () => {
    if (!folder) return;
    try {
      const l = await call<{ path: string; entries: Entry[] }>(
        `/list?path=${encodeURIComponent(path)}`,
        "GET",
        undefined,
        root,
      );
      setEntries(
        l.entries.sort((a, b) =>
          a.type === b.type
            ? a.name.localeCompare(b.name)
            : a.type === "directory"
              ? -1
              : 1,
        ),
      );
      setError("");
    } catch (e) {
      const f = e as Failure;
      // The password cookie ran out: ask again.
      if (f.status === 401) void onChange();
      else setError(message(f));
    }
  }, [folder, path, root, onChange]);
  useEffect(() => {
    void list();
  }, [list]);
  useEffect(() => {
    const back = () => setPath(readPath());
    addEventListener("popstate", back);
    return () => removeEventListener("popstate", back);
  }, []);
  const { jobs, add } = useUploads(token, info, () => void list());
  const open = (p: string) => {
    history.pushState(
      null,
      "",
      p === "/" ? location.pathname : `?path=${encodeURIComponent(p)}`,
    );
    setPath(p);
  };
  // A download counts against the link's limit: refresh what is left.
  const counted = () => {
    if (info.downloadsLeft !== null) setTimeout(() => void onChange(), 1500);
  };
  const exhausted = info.downloadsLeft === 0 || info.state === "limit";
  const uploads = folder && info.allowUpload;
  const rootName = info.name && info.name !== "/" ? info.name : info.label;
  const trail = crumbs(path);
  const files = (entries ?? []).filter((e) => e.type !== "directory").length;
  const left = downloadsLeftText(info.downloadsLeft);
  return (
    <div className="fs-portal">
      <header className="fs-portal-top">
        <Logo title={info.title} />
        <span className="fs-right detail muted">
          {info.sharedBy ? `Shared by ${info.sharedBy} · ` : ""}link expires{" "}
          {day(info.expiresAt)}
        </span>
        <Tools />
      </header>
      <main className="fs-portal-main">
        <div className="fs-head">
          <div>
            <h1>{info.label}</h1>
            {folder && (
              <nav className="fs-crumbs" aria-label="Breadcrumb">
                {trail.map((c, i) => (
                  <span key={c.path} className="fs-crumbs">
                    {i > 0 && <span aria-hidden="true">›</span>}
                    {i === trail.length - 1 ? (
                      <span aria-current="page">
                        {i === 0 ? rootName : c.name}
                      </span>
                    ) : (
                      <button onClick={() => open(c.path)}>
                        {i === 0 ? rootName : c.name}
                      </button>
                    )}
                  </span>
                ))}
              </nav>
            )}
          </div>
          <div className="fs-actions">
            {folder ? (
              <a
                className="button"
                href={`${root}/zip?path=${encodeURIComponent(path)}`}
                aria-disabled={exhausted || undefined}
                onClick={(e) => (exhausted ? e.preventDefault() : counted())}
                download
              >
                Download Folder (Zip)
              </a>
            ) : (
              <a
                className="button primary"
                href={`${root}/download`}
                aria-disabled={exhausted || undefined}
                onClick={(e) => (exhausted ? e.preventDefault() : counted())}
                download
              >
                Download
              </a>
            )}
            {uploads && (
              <button
                className="primary"
                onClick={() => picker.current?.click()}
              >
                Upload Files
              </button>
            )}
            <input
              ref={picker}
              type="file"
              multiple
              hidden
              onChange={(e) => {
                if (e.target.files) add(e.target.files, path);
                e.target.value = "";
              }}
            />
          </div>
        </div>
        {info.message && <p>{info.message}</p>}
        {exhausted && (
          <p className="fs-callout bad">
            This link’s download limit is reached. Ask{" "}
            {info.sharedBy || "the person who shared it"} for a new link.
          </p>
        )}
        <ErrorBox error={error} />
        <section
          className={dragging ? "rpanel fs-drop" : "rpanel"}
          aria-label="Files"
          onDragOver={(e) => {
            if (!uploads) return;
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={() => setDragging(false)}
          onDrop={(e) => {
            if (!uploads) return;
            e.preventDefault();
            setDragging(false);
            add(e.dataTransfer.files, path);
          }}
        >
          {folder && !entries ? (
            !error && <LoadingPlaceholder label="Loading…" inset />
          ) : folder && entries!.length === 0 && path === "/" ? (
            <p className="panel-note">
              {uploads
                ? "This folder is empty. Drop files here to upload."
                : "This folder is empty."}
            </p>
          ) : (
            <TableWrap>
              <table aria-label="Files">
                <thead>
                  <tr>
                    <th>Name</th>
                    <th className="fs-numeric">Size</th>
                    {folder && <th>Modified</th>}
                    <th aria-label="Actions" />
                  </tr>
                </thead>
                <tbody>
                  {!folder ? (
                    <tr>
                      <td>
                        <span className="fs-name">
                          <FileIcon size={18} aria-hidden="true" />
                          {info.name}
                        </span>
                      </td>
                      <td className="fs-numeric">{bytes(info.size)}</td>
                      <td>
                        {!exhausted && (
                          <a
                            href={`${root}/download`}
                            onClick={counted}
                            download
                          >
                            Download
                          </a>
                        )}
                      </td>
                    </tr>
                  ) : (
                    <>
                      {path !== "/" && (
                        <tr>
                          <td>
                            <span className="fs-name">
                              <Folder size={18} aria-hidden="true" />
                              <button
                                className="link-button"
                                onClick={() => open(parentPath(path))}
                              >
                                ..
                              </button>
                            </span>
                          </td>
                          <td />
                          <td />
                          <td />
                        </tr>
                      )}
                      {entries!.map((e) => {
                        const p = joinPath(path, e.name);
                        const dir = e.type === "directory";
                        return (
                          <tr key={e.name}>
                            <td>
                              <span className="fs-name">
                                {dir ? (
                                  <Folder size={18} aria-hidden="true" />
                                ) : (
                                  <FileIcon size={18} aria-hidden="true" />
                                )}
                                {dir ? (
                                  <button
                                    className="link-button"
                                    onClick={() => open(p)}
                                  >
                                    {e.name}
                                  </button>
                                ) : (
                                  e.name
                                )}
                              </span>
                            </td>
                            <td className="fs-numeric">
                              {dir ? "—" : bytes(e.size)}
                            </td>
                            <td>{expiryText(e.modified)}</td>
                            <td>
                              {!dir && !exhausted && (
                                <a
                                  href={`${root}/download?path=${encodeURIComponent(p)}`}
                                  onClick={counted}
                                  download
                                >
                                  Download
                                </a>
                              )}
                            </td>
                          </tr>
                        );
                      })}
                    </>
                  )}
                </tbody>
              </table>
            </TableWrap>
          )}
          <div className="table-footer">
            <span>
              {[
                folder
                  ? `${files} ${files === 1 ? "file" : "files"}`
                  : "1 file",
                left,
                uploads
                  ? "Uploads are added beside these files and never replace them"
                  : "",
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          </div>
        </section>
        <Progress jobs={jobs} />
        <p className="detail muted">
          This page was shared with you by link. Anyone with the link
          {info.protected ? " and password" : ""} can see{" "}
          {folder ? "these files" : "this file"} until it expires.
        </p>
      </main>
    </div>
  );
}
