import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// A Git Stack's config drift: how far behind its branch it runs, and what
// on its Server differs from Git (files, env keys, images, services), with
// a diff of each file, Deploy From Git (the Server matches the repository)
// and Keep Server Changes (the Server's files proposed to the repository).
// Compliance checks it; env values never reach the browser, only which
// keys differ.
import { useEffect, useState } from "react";
import {
  GitCompareArrows,
  GitPullRequest,
  RefreshCw,
  Upload,
} from "lucide-react";
import { api, message, type Stack } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { JobDialog } from "../jobs/JobDialog";
import { ChangeGateNotice } from "../changes/Gate";
import { useLive } from "../../lib/live";
import { diffLines } from "./gitdiff";
import {
  behindText,
  CATEGORY_LABELS,
  diffPath,
  differsText,
  fixPlan,
  type StackDriftSummary,
} from "./drift";

type DriftFile = {
  path: string;
  commit: string;
  gitLabel: string;
  git: string | null;
  gitError?: string;
  server: string | null;
  serverError?: string;
  env: boolean;
};

const short = (sha?: string) => sha?.slice(0, 12) ?? "";

function FileDiff({
  stack,
  path,
  onClose,
}: {
  stack: Stack;
  path: string;
  onClose: () => void;
}) {
  const [against, setAgainst] = useState<"deployed" | "head">("deployed");
  const [file, setFile] = useState<DriftFile | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    setFile(null);
    setError("");
    api<DriftFile>(
      `/stacks/${stack.id}/drift/file?` +
        new URLSearchParams({ path, against }),
    )
      .then(setFile)
      .catch((e) => setError(message(e)));
  }, [stack.id, path, against]);
  const lines =
    file && file.git != null && file.server != null
      ? diffLines(file.git, file.server)
      : null;
  return (
    <Modal title="File Diff" onClose={onClose} wide>
      <p>
        <code>{path}</code>
        {file?.env && (
          <span className="muted"> · env values are masked on both sides</span>
        )}
      </p>
      <div className="segmented" role="group" aria-label="Compare with">
        {(
          [
            ["deployed", "Running vs Deployed Commit"],
            ["head", "Running vs Branch Head"],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            className={against === id ? "active" : ""}
            aria-pressed={against === id}
            onClick={() => setAgainst(id)}
          >
            {label}
          </button>
        ))}
      </div>
      <ErrorBox error={error} />
      {!file && !error && (
        <LoadingPlaceholder label="Reading Git and the Server…" />
      )}
      {file && (
        <>
          <p className="muted small">− {file.gitLabel} · + on the Server</p>
          {file.git == null ? (
            <Status tone="unknown">{file.gitError || "Not in Git"}</Status>
          ) : file.server == null ? (
            <Status tone="warn">
              {file.serverError || "Not on the Server"}
            </Status>
          ) : !lines ? (
            <p className="panel-text">
              This file is too large to compare here.
            </p>
          ) : file.git === file.server ? (
            <p className="panel-text">The file on the Server matches Git.</p>
          ) : (
            <pre className="git-code" aria-label={`${path} diff`}>
              {lines.map((d, i) => (
                <span
                  key={i}
                  className={
                    "code-line diff-" +
                    (d.kind === "+" ? "add" : d.kind === "-" ? "del" : "same")
                  }
                >
                  {d.kind} {d.text}
                </span>
              ))}
            </pre>
          )}
        </>
      )}
    </Modal>
  );
}

type Adopted = { id: string; workingDirectory?: string; outcome: string };

// DeployFromGit confirms making the Server match the repository: what is
// overwritten and kept, what a deploy cannot fix, and, for a Stack whose
// containers run from another directory, recording that directory first
// so the deploy keeps their data.
function DeployFromGit({
  stack,
  summary,
  onClose,
  onQueued,
}: {
  stack: Stack;
  summary: StackDriftSummary;
  onClose: () => void;
  onQueued: (job: string) => void;
}) {
  const plan = fixPlan(summary, !!stack.configuration.workingDirectory);
  const [running, setRunning] = useState<string | null>(null),
    [adopt, setAdopt] = useState(true),
    [error, setError] = useState("");
  useEffect(() => {
    if (stack.configuration.workingDirectory) return;
    api<Adopted[]>("/stacks/working-directories", "POST", { ids: [stack.id] })
      .then((rows) => {
        const r = rows.find((x) => x.id === stack.id);
        if (r?.outcome === "found" && r.workingDirectory)
          setRunning(r.workingDirectory);
      })
      .catch(() => setRunning(null));
  }, [stack.id]);
  const branch = stack.configuration.git?.branch || "its branch";
  const at = stack.configuration.git?.commit || summary.head;
  async function deploy() {
    setError("");
    try {
      let version = stack.version;
      if (running && adopt) {
        await api("/stacks/working-directories", "POST", {
          ids: [stack.id],
          apply: true,
        });
        // Recording the directory saved a new version of the Stack.
        version = 0;
      }
      const j = await api<{ id: string }>(
        `/stacks/${stack.id}/deploy`,
        "POST",
        {
          version,
          services: [],
        },
      );
      onQueued(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <Modal title="Deploy From Git?" onClose={onClose} medium>
      <p>
        Deploys {stack.name} from {branch}
        {at ? ` at ${short(at)}` : ""}, so the Server matches the repository.
      </p>
      <p className="notice" role="note">
        {plan.line}
      </p>
      {plan.overwritten.length > 0 && (
        <>
          <p>Overwritten on the Server:</p>
          <ul className="removal-list">
            {plan.overwritten.map((o) => (
              <li key={o}>{o}</li>
            ))}
          </ul>
        </>
      )}
      {stack.configuration.workingDirectory && (
        <p className="muted">
          Written in place in {stack.configuration.workingDirectory}.
        </p>
      )}
      {running && (
        <div className="notice" role="note">
          <p>
            Its containers run from <code>{running}</code>. Deploying from the
            projects directory would start them without the data there.
          </p>
          <label className="check">
            <input
              type="checkbox"
              checked={adopt}
              onChange={(e) => setAdopt(e.target.checked)}
            />
            Use {running} as the Stack's working directory
          </label>
        </div>
      )}
      {plan.attention.length > 0 && (
        <div className="notice warn" role="note">
          <p>Deploy From Git does not fix these:</p>
          <ul>
            {plan.attention.map((a) => (
              <li key={a.key}>
                <code>{a.key}</code>: {a.reason}
              </li>
            ))}
          </ul>
        </div>
      )}
      <ErrorBox error={error} />
      <ChangeGateNotice kind="compose.deploy" stacks={[stack.id]} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          Cancel
        </button>
        <Button
          busyLabel="Deploying…"
          type="button"
          className="primary"
          onClick={() => deploy()}
        >
          Deploy From Git
        </Button>
      </div>
    </Modal>
  );
}

// KeepServerChanges proposes the Server's versions of tracked files to the
// Stack's branch as a merge or pull request (env files never).
function KeepServerChanges({
  stack,
  paths,
  onClose,
}: {
  stack: Stack;
  paths: string[];
  onClose: () => void;
}) {
  const [chosen, setChosen] = useState<string[]>(paths),
    [error, setError] = useState(""),
    [result, setResult] = useState<{
      branch: string;
      url: string;
      request: boolean;
      note?: string;
    } | null>(null);
  async function propose() {
    setError("");
    try {
      setResult(
        await api(`/stacks/${stack.id}/drift/propose`, "POST", {
          paths: chosen,
        }),
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const branch = stack.configuration.git?.branch || "the Stack's branch";
  return (
    <Modal title="Keep Server Changes" onClose={onClose} medium>
      {result ? (
        <>
          <p role="status">
            {result.request
              ? `Proposed on branch ${result.branch}.`
              : result.note || `Branch ${result.branch} pushed.`}
          </p>
          {result.url && (
            <p>
              <a href={result.url} target="_blank" rel="noreferrer">
                {result.request ? "Open the Request" : "Open a Request"}
              </a>
            </p>
          )}
          <p className="help-text">
            Once it is merged, Deploy From Git deploys it and these files stay
            as they are on the Server.
          </p>
        </>
      ) : (
        <>
          <p>
            Proposes the Server's versions of these files to {branch} as a merge
            or pull request. Nothing changes on the Server.
          </p>
          <fieldset className="filter-field">
            <legend>Files to Keep</legend>
            {paths.map((p) => (
              <label className="check" key={p}>
                <input
                  type="checkbox"
                  checked={chosen.includes(p)}
                  onChange={(e) =>
                    setChosen((c) =>
                      e.target.checked ? [...c, p] : c.filter((x) => x !== p),
                    )
                  }
                />
                <code>{p}</code>
              </label>
            ))}
          </fieldset>
          <p className="help-text">
            Env files are never proposed: their values are secrets. Files
            missing on the Server cannot be kept this way.
          </p>
        </>
      )}
      <ErrorBox error={error} />
      <div className="form-actions">
        <button type="button" onClick={onClose}>
          {result ? "Close" : "Cancel"}
        </button>
        {!result && (
          <Button
            busyLabel="Proposing…"
            type="button"
            className="primary"
            disabled={!chosen.length}
            onClick={() => propose()}
          >
            Propose Changes
          </Button>
        )}
      </div>
    </Modal>
  );
}

export default function GitDrift({ stack }: { stack: Stack }) {
  const [summary, setSummary] = useState<StackDriftSummary | null>(null),
    [error, setError] = useState(""),
    [check, setCheck] = useState(""),
    [deployJob, setDeployJob] = useState(""),
    [confirm, setConfirm] = useState(false),
    [keeping, setKeeping] = useState(false),
    [diff, setDiff] = useState("");
  const load = () =>
    api<StackDriftSummary>(`/stacks/${stack.id}/drift`)
      .then((s) => {
        setSummary(s);
        setError("");
      })
      .catch((e) => setError(message(e)));
  useEffect(() => {
    void load();
  }, [stack.id]);
  // Checks publish what they find (a deploy checks the Stack again when it
  // succeeds); the check and deploy jobs are followed too, so the panel
  // changes as they run.
  useLive(
    [
      `api:/stacks/${stack.id}/drift`,
      ...(check ? [`job:${check}`] : []),
      ...(deployJob ? [`job:${deployJob}`] : []),
    ],
    load,
  );
  async function checkNow() {
    setError("");
    try {
      setCheck(
        (await api<{ id: string }>(`/stacks/${stack.id}/drift/check`, "POST"))
          .id,
      );
    } catch (e) {
      setError(message(e));
    }
  }
  const branch = stack.configuration.git?.branch || "its branch";
  const items = summary?.items ?? [];
  const behind = items.find((i) => i.key === "behind");
  const differs = summary ? differsText(summary.counts) : "";
  const unchecked = items.find((i) => i.key === "unchecked");
  const drifted = !!behind || !!differs;
  const plan = summary
    ? fixPlan(summary, !!stack.configuration.workingDirectory)
    : null;
  return (
    <>
      {deployJob && (
        <JobDialog id={deployJob} onClose={() => setDeployJob("")} />
      )}
      {diff && (
        <FileDiff stack={stack} path={diff} onClose={() => setDiff("")} />
      )}
      {confirm && summary && (
        <DeployFromGit
          stack={stack}
          summary={summary}
          onClose={() => setConfirm(false)}
          onQueued={(id) => {
            setConfirm(false);
            setDeployJob(id);
          }}
        />
      )}
      {keeping && plan && (
        <KeepServerChanges
          stack={stack}
          paths={plan.keepable}
          onClose={() => setKeeping(false)}
        />
      )}
      <Panel
        title="Drift"
        meta={
          summary?.checkedAt ? (
            <Ago at={summary.checkedAt} prefix="checked " />
          ) : undefined
        }
        action={
          <div className="button-row">
            <Button
              busyLabel="Checking…"
              type="button"
              onClick={() => checkNow()}
            >
              <RefreshCw size={15} aria-hidden="true" />
              Check Now
            </Button>
            {plan && plan.keepable.length > 0 && (
              <button type="button" onClick={() => setKeeping(true)}>
                <GitPullRequest size={15} aria-hidden="true" />
                Keep Server Changes
              </button>
            )}
            <button
              type="button"
              className={drifted ? "primary" : ""}
              disabled={!summary}
              onClick={() => setConfirm(true)}
            >
              <Upload size={15} aria-hidden="true" />
              Deploy From Git
            </button>
          </div>
        }
      >
        <ErrorBox error={error} />
        {!summary ? (
          <LoadingPlaceholder label="Loading…" />
        ) : !summary.checkedAt ? (
          <p className="panel-text">
            <Status tone="unknown">Not checked yet</Status> Compliance checks
            Git Stacks for drift on its schedule; choose Check Now to check it
            now.
          </p>
        ) : (
          <>
            <div className="panel-text drift-headlines">
              {behind && <Status tone="warn">{behindText(summary)}</Status>}
              {differs && <Status tone="warn">{differs}</Status>}
              {!drifted && !unchecked && (
                <Status tone="good">
                  In sync with {branch} at {short(summary.head)}
                </Status>
              )}
              {unchecked && (
                <Status tone="unknown">
                  Files on the Server not checked: {unchecked.actual}
                </Status>
              )}
              {summary.error && (
                <Status tone="bad">Last check failed: {summary.error}</Status>
              )}
              {drifted && plan && <span>{plan.line}</span>}
            </div>
            <Facts
              items={[
                [
                  "Compared with",
                  <code key="c">{short(summary.compared)}</code>,
                ],
                ["Branch head", <code key="h">{short(summary.head)}</code>],
                [
                  "Directory",
                  summary.directory ? (
                    <code key="d">{summary.directory}</code>
                  ) : (
                    "—"
                  ),
                ],
                [
                  "On the Server",
                  summary.diskCommit ? (
                    <span key="s">
                      <code>{short(summary.diskCommit)}</code>{" "}
                      <span className="muted">
                        from{" "}
                        {summary.diskSource === "git"
                          ? ".git"
                          : "the project manifest"}
                      </span>
                    </span>
                  ) : (
                    "—"
                  ),
                ],
                ["Files checked", String(summary.filesChecked)],
              ]}
            />
            {summary.note && <p className="muted small">{summary.note}</p>}
            {items.length > 0 && (
              <div
                className="table-scroll"
                tabIndex={0}
                aria-label="Drift items"
              >
                <table>
                  <thead>
                    <tr>
                      <th scope="col">Category</th>
                      <th scope="col">Item</th>
                      <th scope="col">In Git</th>
                      <th scope="col">On the Server</th>
                      <th scope="col">Since</th>
                      <th scope="col">
                        <span className="sr-only">Actions</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody>
                    {items.map((i) => {
                      const path = diffPath(i);
                      return (
                        <tr key={i.id}>
                          <td>{CATEGORY_LABELS[i.category] ?? i.category}</td>
                          <td>
                            <code>{i.key}</code>
                            {i.pending && (
                              <small
                                className="muted"
                                title="A finding opens if this lasts past the grace period"
                              >
                                {" "}
                                · pending
                              </small>
                            )}
                          </td>
                          <td>{i.desired}</td>
                          <td>{i.actual}</td>
                          <td>
                            <Ago at={i.firstSeen} />
                          </td>
                          <td>
                            {path && (
                              <button
                                type="button"
                                className="text-button"
                                onClick={() => setDiff(path)}
                              >
                                <GitCompareArrows
                                  size={14}
                                  aria-hidden="true"
                                />
                                View Diff
                              </button>
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </Panel>
    </>
  );
}

/** DriftDialog opens a Stack's differences from Git, with the ways to
 * resolve them, from wherever its drift shows (the Stacks list, a Stack's
 * page, Compliance). */
export function DriftDialog({
  stack,
  onClose,
}: {
  stack: Stack;
  onClose: () => void;
}) {
  return (
    <Modal title={`${stack.name}: Differences From Git`} onClose={onClose} wide>
      <GitDrift stack={stack} />
    </Modal>
  );
}

/** DriftNotice says, on a Git Stack's page, that what runs differs from
 * Git, with Review Git Differences; nothing when it does not. */
export function DriftNotice({ stack }: { stack: Stack }) {
  const [differs, setDiffers] = useState(""),
    [open, setOpen] = useState(false);
  const load = () =>
    api<StackDriftSummary>(`/stacks/${stack.id}/drift`)
      .then((s) => setDiffers(differsText(s.counts)))
      .catch(() => setDiffers(""));
  useEffect(() => {
    void load();
  }, [stack.id]);
  useLive([`api:/stacks/${stack.id}/drift`], load);
  if (!differs && !open) return null;
  return (
    <>
      {differs && (
        <p className="notice warn drift-notice" role="note">
          {differs}.{" "}
          <button
            type="button"
            className="text-button"
            onClick={() => setOpen(true)}
          >
            <GitCompareArrows size={14} aria-hidden="true" />
            Review Git Differences
          </button>
        </p>
      )}
      {open && <DriftDialog stack={stack} onClose={() => setOpen(false)} />}
    </>
  );
}
