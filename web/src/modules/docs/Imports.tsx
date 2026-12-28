// DW4: importing a wiki into a space, a space's Git sync, and exports.
// Imports read their source in the background and wait with a preview:
// nothing is written until an administrator starts them, and every import
// can be undone. Every list comes from the server already cut to what the
// person may see.
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Button } from "../../components/Button";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { Ago } from "../../components/workspace";
import type { Workspace } from "../workspaces/shared";
import { useCredentials } from "../connections/Credentials";
import type { Space } from "./model";

export type ImportCounts = {
  pages: number;
  assets: number;
  create: number;
  update: number;
  unchanged: number;
  conflict: number;
  inTrash: number;
  private: number;
  secrets: number;
  converted: number;
  folders: number;
  issues: number;
  created: number;
  updated: number;
  kept: number;
  failed: number;
  undone: number;
};

export type ImportItem = {
  kind: string;
  sourcePath: string;
  title?: string;
  docsPath?: string;
  plan: string;
  result?: string;
  resultNote?: string;
  private: boolean;
  author?: string;
  notes: string[];
  secrets: string[];
  pageId?: string;
};

export type ImportJob = {
  id: string;
  spaceId: string;
  spaceKey: string;
  spaceName: string;
  source: "upload" | "git" | "api";
  label: string;
  state: string;
  phase?: string;
  done: number;
  total: number;
  counts: ImportCounts;
  notes: string[];
  error?: string;
  createdByName: string;
  createdAt: string;
  finishedAt?: string;
  items?: ImportItem[];
  more?: number;
};

/** stateLabel names an import's state in words. */
export const stateLabel: Record<string, string> = {
  reading: "Reading the Source",
  ready: "Ready to Import",
  running: "Importing",
  done: "Imported",
  failed: "Failed",
  cancelled: "Cancelled",
  undoing: "Undoing",
  undone: "Undone",
};

/** planLabel names what an import will do with an item. */
export const planLabel: Record<string, string> = {
  create: "Create",
  update: "Update",
  unchanged: "Unchanged",
  conflict: "Changed Here, Kept",
  trash: "In the Trash, Kept",
  skip: "Not Imported",
};

const busyStates = new Set(["reading", "running", "undoing"]);

type Repo = { id: string; name: string };

/** ImportDialog lists a space's imports, starts new ones and shows the
 * preview of one. */
export function ImportDialog({
  space,
  onClose,
  onImported,
}: {
  space: Space;
  onClose: () => void;
  onImported: () => void;
}) {
  const [jobs, setJobs] = useState<ImportJob[] | null>(null);
  const [open, setOpen] = useState<ImportJob | null>(null);
  const [error, setError] = useState("");
  const [adding, setAdding] = useState(false);
  async function load() {
    try {
      setJobs(
        await api<ImportJob[]>(
          `/docs/imports?space=${encodeURIComponent(space.id)}`,
        ),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  async function reload(id: string) {
    try {
      setOpen(await api<ImportJob>(`/docs/imports/${id}`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [space.id]);
  // Imports in the background are read again every few seconds.
  useEffect(() => {
    if (!open || !busyStates.has(open.state)) return;
    const t = window.setTimeout(() => {
      void reload(open.id).then(() => {
        void load();
        // Pages appear in the tree as the import writes them.
        onImported();
      });
    }, 3000);
    return () => window.clearTimeout(t);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  async function act(job: ImportJob, action: "start" | "cancel" | "undo") {
    setError("");
    try {
      setOpen(
        await api<ImportJob>(`/docs/imports/${job.id}/${action}`, "POST"),
      );
      await load();
      if (action !== "cancel") onImported();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title={`Import into ${space.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {open ? (
        <ImportPreview
          job={open}
          onBack={() => setOpen(null)}
          onAct={(a) => void act(open, a)}
        />
      ) : adding ? (
        <NewImport
          space={space}
          onCancel={() => setAdding(false)}
          onStarted={(j) => {
            setAdding(false);
            setOpen(j);
            void load();
          }}
        />
      ) : (
        <>
          <p className="help-text">
            Bring pages from a Wiki.js wiki into this space: an archive of its
            Git storage or export, a Git repository, or the wiki itself through
            its API. You see what will be created and what cannot be carried
            over before anything is written, and every import can be undone.
          </p>
          {jobs === null ? null : jobs.length === 0 ? (
            <p className="docs-muted">Nothing has been imported here yet.</p>
          ) : (
            <ul className="docs-imports">
              {jobs.map((j) => (
                <li key={j.id}>
                  <button
                    type="button"
                    className="link-button"
                    onClick={() => void reload(j.id)}
                  >
                    {j.label}
                  </button>{" "}
                  <span className="docs-import-state">
                    {stateLabel[j.state] ?? j.state}
                  </span>{" "}
                  <span className="docs-muted">
                    by {j.createdByName}, <Ago at={j.createdAt} />
                  </span>
                </li>
              ))}
            </ul>
          )}
          <div className="form-actions">
            <button type="button" onClick={onClose}>
              Close
            </button>
            <Button onClick={() => setAdding(true)}>New Import</Button>
          </div>
        </>
      )}
    </Modal>
  );
}

function NewImport({
  space,
  onCancel,
  onStarted,
}: {
  space: Space;
  onCancel: () => void;
  onStarted: (j: ImportJob) => void;
}) {
  const [source, setSource] = useState<"upload" | "git" | "api">("upload");
  const [file, setFile] = useState<File | null>(null);
  const [root, setRoot] = useState("");
  const [locale, setLocale] = useState("");
  const [repos, setRepos] = useState<Repo[]>([]);
  const [repositoryId, setRepositoryId] = useState("");
  const [workspaces, setWorkspaces] = useState<Workspace[]>([]);
  const [workspaceId, setWorkspaceId] = useState("");
  const [credentialId, setCredentialId] = useState("");
  const [url, setUrl] = useState("");
  const [history, setHistory] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const creds = useCredentials(workspaceId);
  useEffect(() => {
    void api<Repo[]>("/git/repositories")
      .then(setRepos)
      .catch(() => setRepos([]));
    void api<Workspace[]>("/workspaces")
      .then((w) => {
        setWorkspaces(w);
        if (w.length) setWorkspaceId(w[0].id);
      })
      .catch(() => setWorkspaces([]));
  }, []);
  async function begin() {
    setError("");
    setBusy(true);
    try {
      let job: ImportJob;
      if (source === "upload") {
        if (!file) throw new Error("Choose the archive to import.");
        const q = new URLSearchParams({
          space: space.id,
          root,
          locale,
          name: file.name,
        });
        job = await api<ImportJob>(`/docs/imports/upload?${q}`, "POST", file);
      } else {
        job = await api<ImportJob>("/docs/imports", "POST", {
          spaceId: space.id,
          source,
          root,
          locale,
          repositoryId,
          url,
          workspaceId,
          credentialId,
          history: source === "api" && history,
        });
      }
      onStarted(job);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const list = creds.list?.credentials ?? [];
  return (
    <div className="docs-import-form">
      <ErrorBox error={error} />
      <fieldset>
        <legend>Source</legend>
        {(
          [
            ["upload", "Archive (zip or tar.gz)"],
            ["git", "Git Repository"],
            ["api", "Wiki.js API"],
          ] as const
        ).map(([v, label]) => (
          <label key={v} className="docs-radio">
            <input
              type="radio"
              name="docs-import-source"
              checked={source === v}
              onChange={() => setSource(v)}
            />{" "}
            {label}
          </label>
        ))}
      </fieldset>
      {source === "upload" && (
        <Field
          label="Archive"
          hint="A zip or tar.gz of the wiki's Git storage folder or Markdown export, at most 256 MB."
        >
          <input
            type="file"
            accept=".zip,.tar,.tgz,.gz,application/zip,application/gzip"
            onChange={(e) => setFile(e.target.files?.[0] ?? null)}
          />
        </Field>
      )}
      {source === "git" && (
        <Field
          label="Repository"
          hint="A repository of the Git integration. Core reads its files without checking it out."
        >
          <select
            value={repositoryId}
            onChange={(e) => setRepositoryId(e.target.value)}
          >
            <option value="">Choose a repository</option>
            {repos.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      {source === "api" && (
        <>
          <Field
            label="Wiki Address"
            hint="Such as https://wiki.example.com. The Credential's allowed hosts must include it."
          >
            <input
              type="url"
              value={url}
              maxLength={500}
              onChange={(e) => setUrl(e.target.value)}
            />
          </Field>
          <Field label="Workspace">
            <select
              value={workspaceId}
              onChange={(e) => {
                setWorkspaceId(e.target.value);
                setCredentialId("");
              }}
            >
              {workspaces.map((w) => (
                <option key={w.id} value={w.id}>
                  {w.name}
                </option>
              ))}
            </select>
          </Field>
          <Field
            label="Credential"
            hint="A stored Credential holding an API key of a wiki administrator. The key never reaches this page."
          >
            <select
              value={credentialId}
              onChange={(e) => setCredentialId(e.target.value)}
            >
              <option value="">Choose a Credential</option>
              {list.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </Field>
          <label className="docs-radio">
            <input
              type="checkbox"
              checked={history}
              onChange={(e) => setHistory(e.target.checked)}
            />{" "}
            Bring Earlier Versions
          </label>
          <p className="muted">
            New pages get up to 25 of their newest earlier versions from the
            wiki in their History. Versions that look like they hold a secret
            are left out.
          </p>
        </>
      )}
      {source !== "api" && (
        <Field
          label="Folder"
          hint="Leave empty when the wiki's pages are at the top of the archive or repository."
        >
          <input
            value={root}
            maxLength={200}
            onChange={(e) => setRoot(e.target.value)}
          />
        </Field>
      )}
      <Field
        label="Language"
        hint="For wikis in several languages, such as en. One language per import."
      >
        <input
          value={locale}
          maxLength={10}
          onChange={(e) => setLocale(e.target.value)}
        />
      </Field>
      <div className="form-actions">
        <button type="button" onClick={onCancel}>
          Cancel
        </button>
        <Button busy={busy} onClick={() => void begin()}>
          Read Source
        </Button>
      </div>
    </div>
  );
}

function ImportPreview({
  job,
  onBack,
  onAct,
}: {
  job: ImportJob;
  onBack: () => void;
  onAct: (a: "start" | "cancel" | "undo") => void;
}) {
  const c = job.counts;
  const items = job.items ?? [];
  const facts: [string, number][] =
    job.state === "ready" || job.state === "reading"
      ? [
          ["Pages", c.pages],
          ["Files", c.assets],
          ["To Create", c.create],
          ["To Update", c.update],
          ["Unchanged", c.unchanged],
          ["Changed Here, Kept", c.conflict],
          ["Private", c.private],
          ["Possible Secrets", c.secrets],
          ["With Issues", c.issues],
        ]
      : [
          ["Created", c.created],
          ["Updated", c.updated],
          ["Kept", c.kept],
          ["Failed", c.failed],
          ["Undone", c.undone],
          ["Private", c.private],
          ["Possible Secrets", c.secrets],
        ];
  return (
    <div className="docs-import">
      <p>
        <strong>{job.label}</strong>{" "}
        <span className="docs-import-state">
          {stateLabel[job.state] ?? job.state}
        </span>
        {busyStates.has(job.state) && job.total > 0 && (
          <span className="docs-muted">
            {" "}
            ({job.done} of {job.total})
          </span>
        )}
      </p>
      <ErrorBox error={job.error ?? ""} />
      <dl className="docs-import-counts">
        {facts.map(([k, v]) => (
          <div key={k}>
            <dt>{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
      {job.state === "ready" && (
        <p className="help-text">
          Pages the source let guests read import readable by this space's
          readers; every other page, and every page holding what looks like a
          secret, imports as private, for the space's administrators only, until
          you open it.
        </p>
      )}
      {job.notes.length > 0 && (
        <>
          <h3>Not Carried Over</h3>
          <ul className="docs-import-notes">
            {job.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </>
      )}
      {items.length > 0 && (
        <div className="table-wrap">
          <table className="docs-import-items">
            <caption className="sr-only">Pages and files of the import</caption>
            <thead>
              <tr>
                <th scope="col">Source</th>
                <th scope="col">Page</th>
                <th scope="col">Plan</th>
                <th scope="col">Notes</th>
              </tr>
            </thead>
            <tbody>
              {items.map((it) => (
                <tr key={it.kind + it.sourcePath}>
                  <td>
                    {it.sourcePath.startsWith(".") ? (
                      <span className="docs-muted">Made by the import</span>
                    ) : (
                      <code>{it.sourcePath}</code>
                    )}
                  </td>
                  <td>
                    {it.title}
                    {it.docsPath && (
                      <div className="docs-muted">
                        <code>{it.docsPath}</code>
                      </div>
                    )}
                  </td>
                  <td>
                    {it.result
                      ? it.result.charAt(0).toUpperCase() + it.result.slice(1)
                      : (planLabel[it.plan] ?? it.plan)}
                    {it.private && <div className="docs-muted">Private</div>}
                  </td>
                  <td>
                    <ul className="docs-import-notes">
                      {it.secrets.map((s) => (
                        <li key={s}>Possible secret: {s}</li>
                      ))}
                      {it.notes.map((n) => (
                        <li key={n}>{n}</li>
                      ))}
                      {it.resultNote && <li>{it.resultNote}</li>}
                    </ul>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {job.more ? (
        <p className="docs-muted">{job.more} more items are in the report.</p>
      ) : null}
      <div className="form-actions">
        <button type="button" onClick={onBack}>
          All Imports
        </button>
        <a className="button" href={`/api/docs/imports/${job.id}/report`}>
          Download Report
        </a>
        {(job.state === "done" || job.state === "undone") && (
          <a className="button" href={`/api/docs/imports/${job.id}/redirects`}>
            Download Redirect Map
          </a>
        )}
        {busyStates.has(job.state) && job.state !== "undoing" && (
          <button type="button" onClick={() => onAct("cancel")}>
            Cancel Import
          </button>
        )}
        {(job.state === "done" ||
          job.state === "cancelled" ||
          job.state === "failed") &&
          job.counts.created + job.counts.updated > 0 && (
            <button type="button" onClick={() => onAct("undo")}>
              Undo Import
            </button>
          )}
        {job.state === "ready" && (
          <Button onClick={() => onAct("start")}>Start Import</Button>
        )}
      </div>
    </div>
  );
}

// --- Git sync -------------------------------------------------------------

export type GitReport = {
  dryRun: boolean;
  pushed: number;
  pulled: number;
  created: number;
  conflicts: { path: string; winner: string }[];
  restricted: number;
  removed: string[];
  refused: string[];
  secrets?: string[];
};

export type GitSync = {
  configured: boolean;
  repositoryId: string;
  path: string;
  direction: "push" | "pull" | "both";
  winner: "docs" | "repository";
  enabled: boolean;
  includeRestricted: boolean;
  restrictedBy?: string;
  restrictedAt?: string;
  ownerName: string;
  intervalMinutes: number;
  commit: string;
  status: string;
  error?: string;
  report: GitReport;
  syncedAt?: string;
  version: number;
  available: boolean;
};

const syncStatus: Record<string, string> = {
  synced: "Synced",
  attention: "Synced, with Items to Check",
  error: "Failed",
};

/** count is n with the word for one or for more. */
function count(n: number, one: string, many: string) {
  return n === 1 ? `1 ${one}` : `${n} ${many}`;
}

/** GitReportView says what a sync did, or would do. */
function GitReportView({ r }: { r: GitReport }) {
  const secrets = r.secrets ?? [];
  return (
    <div className="docs-git-report">
      <p>
        {r.dryRun ? "A sync now would push " : "Pushed "}
        {count(r.pushed, "page", "pages")}, take{" "}
        {count(r.pulled, "changed file", "changed files")} and{" "}
        {count(r.created, "new file", "new files")}.
        {r.restricted > 0 &&
          ` ${count(r.restricted, "restricted page is", "restricted pages are")} left out of the repository.`}
      </p>
      {secrets.length > 0 && (
        <>
          <h3>Left Out for Secrets</h3>
          <p>
            These pages look like they hold a password, key or token, so they
            are not pushed. Remove the secret, then sync again.
          </p>
          <ul>
            {secrets.map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
        </>
      )}
      {r.conflicts.length > 0 && (
        <>
          <h3>Changed on Both Sides</h3>
          <ul>
            {r.conflicts.map((c) => (
              <li key={c.path}>
                <code>{c.path}</code>:{" "}
                {c.winner === "docs"
                  ? "the page here wins; the file's text stays in the repository's history"
                  : "the file wins; the page's earlier text stays in its history"}
              </li>
            ))}
          </ul>
        </>
      )}
      {r.removed.length + r.refused.length > 0 && (
        <>
          <h3>To Check</h3>
          <ul>
            {[...r.removed, ...r.refused].map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
        </>
      )}
    </div>
  );
}

/** GitSyncDialog sets a space's Git sync and runs it. */
export function GitSyncDialog({
  space,
  isAdmin,
  onClose,
  onSynced,
}: {
  space: Space;
  isAdmin: boolean;
  onClose: () => void;
  onSynced: () => void;
}) {
  const [sync, setSync] = useState<GitSync | null>(null);
  const [repos, setRepos] = useState<Repo[]>([]);
  const [form, setForm] = useState({
    repositoryId: "",
    path: "docs",
    direction: "push" as GitSync["direction"],
    winner: "docs" as GitSync["winner"],
    enabled: true,
    includeRestricted: false,
    confirmRestricted: "",
    intervalMinutes: 15,
  });
  const [report, setReport] = useState<GitReport | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState("");
  const base = `/docs/spaces/${encodeURIComponent(space.key)}/git`;
  function take(g: GitSync) {
    setSync(g);
    if (g.configured)
      setForm({
        repositoryId: g.repositoryId,
        path: g.path,
        direction: g.direction,
        winner: g.winner,
        enabled: g.enabled,
        includeRestricted: g.includeRestricted,
        confirmRestricted: "",
        intervalMinutes: g.intervalMinutes,
      });
  }
  useEffect(() => {
    api<GitSync>(base)
      .then(take)
      .catch((e) => setError(message(e)));
    void api<Repo[]>("/git/repositories")
      .then(setRepos)
      .catch(() => setRepos([]));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [base]);
  async function save() {
    setBusy("save");
    setError("");
    try {
      take(
        await api<GitSync>(base, "PUT", {
          ...form,
          version: sync?.version ?? 0,
        }),
      );
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  async function run(dry: boolean) {
    setBusy(dry ? "dry" : "sync");
    setError("");
    try {
      setReport(
        await api<GitReport>(`${base}/sync${dry ? "?dry=1" : ""}`, "POST"),
      );
      if (!dry) {
        onSynced();
        take(await api<GitSync>(base));
      }
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy("");
    }
  }
  const set = <K extends keyof typeof form>(k: K, v: (typeof form)[K]) =>
    setForm((f) => ({ ...f, [k]: v }));
  if (!sync)
    return (
      <Modal title="Git Sync" onClose={onClose}>
        <ErrorBox error={error} />
      </Modal>
    );
  return (
    <Modal title={`Git Sync of ${space.name}`} onClose={onClose} wide>
      <ErrorBox error={error} />
      {!sync.available ? (
        <p>Git repositories are not available on this installation.</p>
      ) : (
        <>
          <p className="help-text">
            Keeps this space and a folder of a repository in step, as Markdown
            files with front matter. Core never checks the repository out, so no
            hooks run. A file removed from the repository never removes a page.
          </p>
          {sync.configured && (
            <p>
              <span className="docs-import-state">
                {syncStatus[sync.status] ?? "Not Synced Yet"}
              </span>
              {sync.syncedAt && (
                <span className="docs-muted">
                  {" "}
                  <Ago at={sync.syncedAt} />
                  {sync.commit && ` at commit ${sync.commit.slice(0, 8)}`}
                </span>
              )}{" "}
              <span className="docs-muted">
                Runs as {sync.ownerName}, who set it up.
              </span>
            </p>
          )}
          {sync.error && <ErrorBox error={sync.error} />}
          <Field label="Repository">
            <select
              value={form.repositoryId}
              onChange={(e) => set("repositoryId", e.target.value)}
            >
              <option value="">Choose a repository</option>
              {repos.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
          <Field label="Folder" hint="Inside the repository, such as docs.">
            <input
              value={form.path}
              maxLength={200}
              onChange={(e) => set("path", e.target.value)}
            />
          </Field>
          <Field label="Direction">
            <select
              value={form.direction}
              onChange={(e) =>
                set("direction", e.target.value as GitSync["direction"])
              }
            >
              <option value="push">Push Pages to the Repository</option>
              <option value="pull">Pull Files Into Pages</option>
              <option value="both">Both Ways</option>
            </select>
          </Field>
          <Field
            label="When Both Sides Changed"
            hint="The other side's text stays in its history."
          >
            <select
              value={form.winner}
              onChange={(e) =>
                set("winner", e.target.value as GitSync["winner"])
              }
            >
              <option value="docs">The Page Here Wins</option>
              <option value="repository">The Repository Wins</option>
            </select>
          </Field>
          <Field label="Sync Every (Minutes)">
            <input
              type="number"
              min={5}
              max={1440}
              value={form.intervalMinutes}
              onChange={(e) => set("intervalMinutes", Number(e.target.value))}
            />
          </Field>
          <label className="docs-check">
            <input
              type="checkbox"
              checked={form.enabled}
              onChange={(e) => set("enabled", e.target.checked)}
            />{" "}
            Sync on Schedule
          </label>
          <fieldset className="docs-restricted">
            <legend>Restricted Pages</legend>
            <p className="help-text">
              Pages not every signed-in person may read stay out of the
              repository, since anyone who can read the repository would read
              them.
              {sync.includeRestricted &&
                sync.restrictedBy &&
                ` ${sync.restrictedBy} chose to include them.`}
            </p>
            <label className="docs-check">
              <input
                type="checkbox"
                checked={form.includeRestricted}
                disabled={!isAdmin && !sync.includeRestricted}
                onChange={(e) => set("includeRestricted", e.target.checked)}
              />{" "}
              Publish Restricted Pages to the Repository
            </label>
            {!isAdmin && (
              <p className="docs-muted">
                Only instance administrators may include them.
              </p>
            )}
            {form.includeRestricted && !sync.includeRestricted && (
              <Field
                label="Type the Space's Key to Confirm"
                hint={`The key is ${space.key}.`}
              >
                <input
                  value={form.confirmRestricted}
                  maxLength={40}
                  onChange={(e) => set("confirmRestricted", e.target.value)}
                />
              </Field>
            )}
          </fieldset>
          {report && <GitReportView r={report} />}
          {!report && sync.configured && sync.syncedAt && (
            <GitReportView r={sync.report} />
          )}
        </>
      )}
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
        {sync.available && sync.configured && (
          <>
            <Button busy={busy === "dry"} onClick={() => void run(true)}>
              Preview Sync
            </Button>
            <Button busy={busy === "sync"} onClick={() => void run(false)}>
              Sync Now
            </Button>
          </>
        )}
        {sync.available && (
          <Button busy={busy === "save"} onClick={() => void save()}>
            Save Git Sync
          </Button>
        )}
      </div>
    </Modal>
  );
}

/** ExportDialog downloads a space, or opens it for printing. Exports hold
 * only the pages and files the person may read. */
export function ExportDialog({
  space,
  onClose,
}: {
  space: Space;
  onClose: () => void;
}) {
  const base = `/api/docs/spaces/${encodeURIComponent(space.key)}/export`;
  return (
    <Modal title={`Export ${space.name}`} onClose={onClose}>
      <p className="help-text">
        Exports hold only the pages you may read and the files on them you may
        download.
      </p>
      <ul className="docs-export-list">
        <li>
          <a className="button" href={base} download>
            Download Markdown Zip
          </a>{" "}
          Pages as Markdown files with front matter, and their files.
        </li>
        <li>
          <a className="button" href={`${base}?format=html`} download>
            Download HTML Zip
          </a>{" "}
          Static pages with a contents page, to open without WeManageIt.
        </li>
        <li>
          <a
            className="button"
            href={`${base}?format=print`}
            target="_blank"
            rel="noopener"
          >
            Print or Save as PDF
          </a>{" "}
          The whole space as one page; use the browser's Print command.
        </li>
      </ul>
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Close
        </button>
      </div>
    </Modal>
  );
}
