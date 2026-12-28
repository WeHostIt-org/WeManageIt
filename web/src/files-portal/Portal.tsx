import { LoadingPlaceholder } from "../components/Skeleton";
// The File Share page after the approved mockups
// (docs/design/file-sharing/portal-*.html): sign in, My Shares and the
// File Browser.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { File as FileIcon, Folder } from "lucide-react";
import { ErrorBox, Field, Modal, TableWrap } from "../components/ui";
import { failure, message } from "../lib/api";
import { Status, bytes } from "../components/workspace";
import {
  crumbs,
  joinPath,
  nameProblem,
  parentPath,
} from "../modules/files/paths";
import {
  levelLabel,
  protocolList,
  soon,
  expiryText,
} from "../modules/fileshare/model";
import {
  call,
  Failure,
  keepBoth,
  route,
  routeURL,
  shareURL,
  upload,
  type Entry,
  type Listing,
  type Me,
  type PortalShare,
} from "./api";
import MyAccess from "./MyAccess";
import {
  AccessibilityButton,
  HelpButton,
} from "../components/AccessibilityPanel";
import "../modules/fileshare/fileshare.css";
import { formatDateTime } from "../lib/datetime";

const go = (url: string) => {
  history.pushState(null, "", url);
  dispatchEvent(new PopStateEvent("popstate"));
};

export default function Portal() {
  const [me, setMe] = useState<Me | null>(null);
  const [signedOut, setSignedOut] = useState(false);
  const [error, setError] = useState("");
  const [where, setWhere] = useState(() => route());
  const load = useCallback(async () => {
    try {
      setMe(await call<Me>("/me"));
      setSignedOut(false);
    } catch (e) {
      if ((e as Failure).status === 401) setSignedOut(true);
      else setError(message(e));
    }
  }, []);
  useEffect(() => {
    void load();
    const update = () => setWhere(route());
    addEventListener("popstate", update);
    return () => removeEventListener("popstate", update);
  }, [load]);
  useEffect(() => {
    document.title = me?.title || "File Share";
  }, [me?.title]);
  if (signedOut) return <SignIn onDone={load} />;
  if (!me)
    return (
      <div className="fs-portal">
        <main className="fs-portal-main">
          <ErrorBox error={error} />
          {!error && <LoadingPlaceholder label="Loading…" inset />}
        </main>
      </div>
    );
  const share = me.shares.find((s) => s.slug === where.slug);
  return (
    <div className="fs-portal">
      <header className="fs-portal-top">
        <span className="fs-logo">
          <i aria-hidden="true" />
          {me.title || "File Share"}
        </span>
        <nav aria-label="File Share">
          <a
            href="/files/"
            aria-current={!where.slug ? "page" : undefined}
            onClick={(e) => {
              e.preventDefault();
              go("/files/");
            }}
          >
            My Shares
          </a>
          <a
            href="/files/~access"
            aria-current={where.slug === "~access" ? "page" : undefined}
            onClick={(e) => {
              e.preventDefault();
              go("/files/~access");
            }}
          >
            My Access
          </a>
        </nav>
        <span className="fs-right">
          <span className="fs-tools">
            <HelpButton />
            <AccessibilityButton />
          </span>
          {me.user.displayName || me.user.username}
          {me.user.kind === "share" && (
            <span className="fs-kind">Share User</span>
          )}
          {me.user.kind !== "share" && <a href="/">WeManageIt</a>}
          <button
            onClick={() =>
              call("/auth/logout", "POST", undefined, "/api").finally(() => {
                setMe(null);
                setSignedOut(true);
              })
            }
          >
            Sign Out
          </button>
        </span>
      </header>
      <main className="fs-portal-main">
        {!where.slug ? (
          <MyShares me={me} />
        ) : where.slug === "~access" ? (
          <MyAccess me={me} />
        ) : share ? (
          <Browser key={share.slug} share={share} path={where.path} />
        ) : (
          <>
            <h1>Share Not Found</h1>
            <p>
              No share named {where.slug} is shared with you.{" "}
              <a href="/files/">My Shares</a>
            </p>
          </>
        )}
      </main>
    </div>
  );
}

function SignIn({ onDone }: { onDone: () => void }) {
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const r = await fetch("/api/auth/login", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: JSON.stringify({ username, password }),
      });
      const data = await r.json().catch(() => ({}));
      if (r.status === 202) {
        // A second factor: finish signing in on the main sign-in page.
        location.assign("/");
        return;
      }
      if (!r.ok) throw failure(data.error || "Sign-in failed", data, r.headers);
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <div className="fs-portal">
      <form
        className="fs-signin"
        onSubmit={submit}
        aria-labelledby="fs-signin-title"
      >
        <span
          className="fs-portal-top"
          style={{ border: 0, padding: 0, background: "none" }}
        >
          <span className="fs-logo">
            <i aria-hidden="true" />
            File Share
          </span>
        </span>
        <h1 id="fs-signin-title">Sign In</h1>
        <p className="muted">Files shared with you.</p>
        <ErrorBox error={error} />
        <Field label="Username or Email">
          <input
            value={username}
            autoFocus
            autoComplete="username"
            onChange={(e) => setUsername(e.target.value)}
          />
        </Field>
        <Field label="Password">
          <input
            type="password"
            value={password}
            autoComplete="current-password"
            onChange={(e) => setPassword(e.target.value)}
          />
        </Field>
        <button className="primary" disabled={busy || !username || !password}>
          Sign In
        </button>
        <a href="/">Sign in with single sign-on</a>
      </form>
    </div>
  );
}

function MyShares({ me }: { me: Me }) {
  const ending = me.shares.filter((s) => soon(s.expires));
  return (
    <>
      <h1>My Shares</h1>
      {me.helpText && <p className="muted">{me.helpText}</p>}
      {ending.map((s) => (
        <p key={s.slug} className="fs-callout">
          Your access to <strong>{s.name}</strong> ends {expiryText(s.expires)}.
          Ask the person who shared it with you to extend it.
        </p>
      ))}
      {me.shares.length === 0 ? (
        <p className="panel-note">Nothing is shared with you yet.</p>
      ) : (
        <div className="fs-share-cards">
          {me.shares.map((s) => (
            <article key={s.slug} className="fs-share-card">
              <div className="fs-top">
                <h2>{s.name}</h2>
                <span className="fs-kind">{levelLabel(s.level)}</span>
              </div>
              {s.description && <p className="muted">{s.description}</p>}
              <div>
                {s.caps.ownOnly ? (
                  `You uploaded ${s.uploadedToday} ${s.uploadedToday === 1 ? "file" : "files"} today`
                ) : (
                  <Usage share={s} />
                )}
              </div>
              <div className="fs-meta">
                <span>{protocolList(s.protocols)}</span>
                <span>
                  {s.expires ? `Until ${expiryText(s.expires)}` : "No expiry"}
                </span>
              </div>
              {s.unavailable ? (
                <Status tone="bad">{s.unavailable}</Status>
              ) : (
                <a
                  className="button primary"
                  href={routeURL(s.slug)}
                  style={{ justifySelf: "start" }}
                  onClick={(e) => {
                    e.preventDefault();
                    go(routeURL(s.slug));
                  }}
                >
                  {s.caps.ownOnly ? "Upload" : "Open"}
                </a>
              )}
            </article>
          ))}
        </div>
      )}
    </>
  );
}

function Usage({ share }: { share: PortalShare }) {
  if (!share.quotaBytes)
    return (
      <>
        {bytes(share.usedBytes)}
        <span className="muted"> · no quota</span>
      </>
    );
  const pct = Math.min(
    100,
    Math.round((share.usedBytes / share.quotaBytes) * 100),
  );
  return (
    <>
      {bytes(share.usedBytes)} of {bytes(share.quotaBytes)}
      <div
        className={pct >= 90 ? "fs-meter warn" : "fs-meter"}
        role="meter"
        aria-label="Quota used"
        aria-valuenow={pct}
        aria-valuemin={0}
        aria-valuemax={100}
      >
        <i style={{ width: pct + "%" }} />
      </div>
    </>
  );
}

type Job = {
  id: number;
  file: File;
  path: string;
  sent: number;
  state: "sending" | "done" | "exists" | "failed" | "skipped";
  message?: string;
  abort?: AbortController;
};

function Browser({ share, path }: { share: PortalShare; path: string }) {
  const [listing, setListing] = useState<Listing | null>(null);
  const [error, setError] = useState("");
  const [filter, setFilter] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [jobs, setJobs] = useState<Job[]>([]);
  const [dragging, setDragging] = useState(false);
  const [dialog, setDialog] = useState<
    | { kind: "mkdir" }
    | { kind: "rename"; entry: Entry }
    | { kind: "move"; names: string[] }
    | { kind: "delete"; names: string[] }
    | null
  >(null);
  const picker = useRef<HTMLInputElement>(null);
  const nextJob = useRef(1);
  const caps = share.caps;
  const load = useCallback(async () => {
    try {
      setListing(
        await call<Listing>(
          `/shares/${encodeURIComponent(share.slug)}/list?path=${encodeURIComponent(path)}`,
        ),
      );
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }, [share.slug, path]);
  useEffect(() => {
    setSelected(new Set());
    void load();
  }, [load]);
  const entries = useMemo(
    () =>
      (listing?.entries ?? [])
        .filter(
          (e) => !filter || e.name.toLowerCase().includes(filter.toLowerCase()),
        )
        .sort((a, b) =>
          a.type === b.type
            ? a.name.localeCompare(b.name)
            : a.type === "directory"
              ? -1
              : 1,
        ),
    [listing, filter],
  );
  const update = (id: number, change: Partial<Job>) =>
    setJobs((l) => l.map((j) => (j.id === id ? { ...j, ...change } : j)));
  async function send(job: Job, replace = false) {
    const abort = new AbortController();
    update(job.id, { state: "sending", abort, message: undefined });
    try {
      await upload(share.slug, job.path, job.file, {
        replace,
        signal: abort.signal,
        progress: (sent) => update(job.id, { sent }),
      });
      update(job.id, { state: "done", sent: job.file.size });
      void load();
    } catch (e) {
      const f = e as Failure;
      if (f.status === 409 && !replace) update(job.id, { state: "exists" });
      else update(job.id, { state: "failed", message: message(f) });
    }
  }
  function add(files: FileList | File[]) {
    const list = [...files].map((file) => ({
      id: nextJob.current++,
      file,
      path: joinPath(path, file.name),
      sent: 0,
      state: "sending" as const,
    }));
    setJobs((l) => [...list, ...l]);
    list.forEach((j) => void send(j));
  }
  async function change(body: Record<string, unknown>) {
    await call(
      `/shares/${encodeURIComponent(share.slug)}/change`,
      "POST",
      body,
    );
  }
  const names = [...selected];
  const trail = crumbs(path);
  const title = path === "/" ? share.name : trail[trail.length - 1].name;
  return (
    <>
      <nav className="fs-crumbs" aria-label="Breadcrumb">
        <button onClick={() => go("/files/")}>My Shares</button>
        {trail.map((c, i) => (
          <span key={c.path} className="fs-crumbs">
            <span aria-hidden="true">›</span>
            {i === trail.length - 1 ? (
              <span aria-current="page">{i === 0 ? share.name : c.name}</span>
            ) : (
              <button onClick={() => go(routeURL(share.slug, c.path))}>
                {i === 0 ? share.name : c.name}
              </button>
            )}
          </span>
        ))}
      </nav>
      <div className="fs-head">
        <div>
          <h1>{title}</h1>
          <p className="fs-meta">
            <span>
              {share.name} · {levelLabel(share.level)}
            </span>
            {!caps.ownOnly && <span>{bytes(share.usedBytes)} used</span>}
          </p>
        </div>
        <div className="fs-actions">
          {caps.modify && (
            <button onClick={() => setDialog({ kind: "mkdir" })}>
              New Folder
            </button>
          )}
          {caps.create && (
            <button className="primary" onClick={() => picker.current?.click()}>
              Upload
            </button>
          )}
          <input
            ref={picker}
            type="file"
            multiple
            hidden
            onChange={(e) => {
              if (e.target.files) add(e.target.files);
              e.target.value = "";
            }}
          />
        </div>
      </div>
      <ErrorBox error={error} />
      <section
        className={dragging ? "rpanel fs-drop" : "rpanel"}
        aria-label="Files"
        onDragOver={(e) => {
          if (!caps.create) return;
          e.preventDefault();
          setDragging(true);
        }}
        onDragLeave={() => setDragging(false)}
        onDrop={(e) => {
          if (!caps.create) return;
          e.preventDefault();
          setDragging(false);
          add(e.dataTransfer.files);
        }}
      >
        <div className="toolbar">
          <input
            type="search"
            placeholder="Filter this folder"
            aria-label="Filter files"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          {names.length > 0 && (
            <span className="fs-actions">
              <span className="muted">{names.length} selected</span>
              {caps.download && (
                <button
                  onClick={() =>
                    names.forEach((n) => {
                      const e = listing?.entries.find((x) => x.name === n);
                      const a = document.createElement("a");
                      a.href = shareURL(
                        share.slug,
                        e?.type === "directory" ? "zip" : "download",
                        joinPath(path, n),
                      );
                      a.download = "";
                      a.click();
                    })
                  }
                >
                  Download
                </button>
              )}
              {caps.modify && (
                <button onClick={() => setDialog({ kind: "move", names })}>
                  Move
                </button>
              )}
              {caps.modify && (
                <button
                  className="danger"
                  onClick={() => setDialog({ kind: "delete", names })}
                >
                  Delete
                </button>
              )}
            </span>
          )}
        </div>
        {!listing ? (
          !error && <LoadingPlaceholder label="Loading…" inset />
        ) : entries.length === 0 ? (
          <p className="panel-note">
            {filter
              ? "Nothing matches."
              : caps.create
                ? "This folder is empty. Drop files here to upload."
                : "This folder is empty."}
          </p>
        ) : (
          <TableWrap>
            <table aria-label="Files">
              <thead>
                <tr>
                  <th style={{ width: "2rem" }}>
                    <input
                      type="checkbox"
                      aria-label="Select all"
                      checked={
                        entries.length > 0 &&
                        entries.every((e) => selected.has(e.name))
                      }
                      onChange={(e) =>
                        setSelected(
                          new Set(
                            e.target.checked ? entries.map((x) => x.name) : [],
                          ),
                        )
                      }
                    />
                  </th>
                  <th>Name</th>
                  <th className="fs-numeric">Size</th>
                  <th>Modified</th>
                  <th aria-label="Actions" />
                </tr>
              </thead>
              <tbody>
                {entries.map((e) => {
                  const p = joinPath(path, e.name);
                  const folder = e.type === "directory";
                  return (
                    <tr key={e.name}>
                      <td>
                        <input
                          type="checkbox"
                          aria-label={`Select ${e.name}`}
                          checked={selected.has(e.name)}
                          onChange={(x) =>
                            setSelected((s) => {
                              const n = new Set(s);
                              if (x.target.checked) n.add(e.name);
                              else n.delete(e.name);
                              return n;
                            })
                          }
                        />
                      </td>
                      <td>
                        <span className="fs-name">
                          {folder ? (
                            <Folder size={18} aria-hidden="true" />
                          ) : (
                            <FileIcon size={18} aria-hidden="true" />
                          )}
                          {folder ? (
                            <a
                              href={routeURL(share.slug, p)}
                              onClick={(x) => {
                                x.preventDefault();
                                go(routeURL(share.slug, p));
                              }}
                            >
                              {e.name}
                            </a>
                          ) : (
                            e.name
                          )}
                        </span>
                      </td>
                      <td className="fs-numeric">
                        {folder ? "—" : bytes(e.size)}
                      </td>
                      <td>{formatDateTime(e.modified)}</td>
                      <td>
                        <span className="fs-actions">
                          {caps.download && (
                            <a
                              href={shareURL(
                                share.slug,
                                folder ? "zip" : "download",
                                p,
                              )}
                              download
                            >
                              {folder ? "Download as Zip" : "Download"}
                            </a>
                          )}
                          {caps.modify && (
                            <button
                              className="link-button"
                              onClick={() =>
                                setDialog({ kind: "rename", entry: e })
                              }
                            >
                              Rename
                            </button>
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
            {listing?.entries.length ?? 0} items · Folders download as a zip (up
            to 10 GiB)
            {caps.create ? " · Drop files anywhere on the table to upload" : ""}
          </span>
        </div>
      </section>
      {jobs.length > 0 && (
        <section className="rpanel" aria-label="Uploads">
          <header>
            <h2>Uploads</h2>
            <div className="rpanel-aside">
              <span className="rpanel-meta">
                Resumes on its own after a dropped connection
              </span>
            </div>
          </header>
          <div className="rpanel-body fs-progress">
            {jobs.map((j) => {
              const pct = j.file.size
                ? Math.round((j.sent / j.file.size) * 100)
                : 100;
              return (
                <div key={j.id} className="fs-progress-item">
                  <span>{j.file.name}</span>
                  {j.state === "done" ? (
                    <Status tone="good">Done · {bytes(j.file.size)}</Status>
                  ) : j.state === "exists" ? (
                    <span className="fs-actions">
                      <Status tone="warn">Exists:</Status>
                      {caps.modify && (
                        <button
                          className="link-button"
                          onClick={() => void send(j, true)}
                        >
                          Replace
                        </button>
                      )}
                      <button
                        className="link-button"
                        onClick={() => {
                          const taken = new Set(
                            (listing?.entries ?? []).map((x) => x.name),
                          );
                          const next = {
                            ...j,
                            path: joinPath(
                              parentPath(j.path),
                              keepBoth(j.file.name, taken),
                            ),
                          };
                          update(j.id, { path: next.path });
                          void send(next);
                        }}
                      >
                        Keep Both
                      </button>
                      <button
                        className="link-button"
                        onClick={() => update(j.id, { state: "skipped" })}
                      >
                        Skip
                      </button>
                    </span>
                  ) : j.state === "failed" ? (
                    <Status tone="bad">{j.message}</Status>
                  ) : j.state === "skipped" ? (
                    <Status tone="neutral">Skipped</Status>
                  ) : (
                    <span className="fs-actions">
                      <span className="muted">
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
                    aria-valuenow={pct}
                    aria-valuemin={0}
                    aria-valuemax={100}
                  >
                    <i
                      style={{ width: (j.state === "done" ? 100 : pct) + "%" }}
                    />
                  </div>
                </div>
              );
            })}
          </div>
        </section>
      )}
      {dialog && (
        <ChangeDialog
          dialog={dialog}
          path={path}
          onClose={() => setDialog(null)}
          onDone={() => {
            setDialog(null);
            setSelected(new Set());
            void load();
          }}
          change={change}
        />
      )}
    </>
  );
}

function ChangeDialog({
  dialog,
  path,
  onClose,
  onDone,
  change,
}: {
  dialog:
    | { kind: "mkdir" }
    | { kind: "rename"; entry: Entry }
    | { kind: "move"; names: string[] }
    | { kind: "delete"; names: string[] };
  path: string;
  onClose: () => void;
  onDone: () => void;
  change: (body: Record<string, unknown>) => Promise<void>;
}) {
  const [value, setValue] = useState(
    dialog.kind === "rename"
      ? dialog.entry.name
      : dialog.kind === "move"
        ? path
        : "",
  );
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const title =
    dialog.kind === "mkdir"
      ? "New Folder"
      : dialog.kind === "rename"
        ? "Rename"
        : dialog.kind === "move"
          ? "Move"
          : "Delete";
  async function submit(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    if (dialog.kind === "mkdir" || dialog.kind === "rename") {
      const bad = nameProblem(value);
      if (bad) return setError(bad);
    }
    setBusy(true);
    try {
      if (dialog.kind === "mkdir")
        await change({ action: "mkdir", path: joinPath(path, value.trim()) });
      else if (dialog.kind === "rename")
        await change({
          action: "rename",
          path: joinPath(path, dialog.entry.name),
          target: joinPath(path, value.trim()),
        });
      else
        for (const n of dialog.names)
          if (dialog.kind === "move")
            await change({
              action: "move",
              path: joinPath(path, n),
              target: joinPath(value.trim() || "/", n),
            });
          else
            await change({
              action: "delete",
              path: joinPath(path, n),
              recursive: true,
            });
      onDone();
    } catch (e) {
      setError(message(e));
      setBusy(false);
    }
  }
  return (
    <Modal title={title} onClose={onClose}>
      <form className="fs-form" onSubmit={submit}>
        <ErrorBox error={error} />
        {dialog.kind === "delete" ? (
          <p>
            Delete{" "}
            {dialog.names.length === 1
              ? dialog.names[0]
              : `${dialog.names.length} items`}
            ? Folders are deleted with everything in them. This cannot be
            undone.
          </p>
        ) : (
          <Field
            label={dialog.kind === "move" ? "Move to Folder" : "Name"}
            keepHint
            hint={
              dialog.kind === "move"
                ? "A folder in this share, such as /archive."
                : undefined
            }
          >
            <input
              className={dialog.kind === "move" ? "mono" : undefined}
              value={value}
              autoFocus
              onChange={(e) => setValue(e.target.value)}
            />
          </Field>
        )}
        <div className="form-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className={dialog.kind === "delete" ? "danger" : "primary"}
            disabled={busy}
          >
            {title}
          </button>
        </div>
      </form>
    </Modal>
  );
}
