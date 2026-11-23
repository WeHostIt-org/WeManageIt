import { Button } from "../../components/Button";
import { LoadingPlaceholder } from "../../components/Skeleton";
// A Git Stack's config drift: how far behind its branch it runs, and what
// on its Server differs from Git (files, env keys, images, services), with
// a diff of each file and Redeploy from Git. Compliance checks it; env
// values never reach the browser, only which keys differ.
import { useEffect, useState } from "react";
import { GitCompareArrows, RefreshCw, Upload } from "lucide-react";
import { api, message, type Stack } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { JobDialog } from "../jobs/JobDialog";
import { useLive } from "../../lib/live";
import { diffLines } from "./gitdiff";
import {
  behindText,
  CATEGORY_LABELS,
  diffPath,
  differsText,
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

export default function GitDrift({ stack }: { stack: Stack }) {
  const [summary, setSummary] = useState<StackDriftSummary | null>(null),
    [error, setError] = useState(""),
    [check, setCheck] = useState(""),
    [deployJob, setDeployJob] = useState(""),
    [confirm, setConfirm] = useState(false),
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
  // Checks publish what they find; the check and redeploy jobs are followed
  // too, so the panel changes as they run.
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
  async function redeploy() {
    setConfirm(false);
    setError("");
    try {
      const j = await api<{ id: string }>(
        `/stacks/${stack.id}/deploy`,
        "POST",
        {
          version: stack.version,
          services: [],
        },
      );
      setDeployJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  const branch = stack.configuration.git?.branch || "its branch";
  const items = summary?.items ?? [];
  const behind = items.find((i) => i.key === "behind");
  const differs = summary ? differsText(summary.counts) : "";
  const unchecked = items.find((i) => i.key === "unchecked");
  const files = (summary?.counts.files ?? 0) + (summary?.counts.env ?? 0);
  const drifted = !!behind || !!differs;
  return (
    <>
      {deployJob && (
        <JobDialog id={deployJob} onClose={() => setDeployJob("")} />
      )}
      {diff && (
        <FileDiff stack={stack} path={diff} onClose={() => setDiff("")} />
      )}
      {confirm && (
        <Modal title="Redeploy from Git?" onClose={() => setConfirm(false)}>
          <p>
            This deploys {stack.name} from {branch}
            {stack.configuration.git?.commit
              ? ` at the pinned commit ${short(stack.configuration.git.commit)}`
              : summary?.head
                ? ` at ${short(summary.head)}`
                : ""}
            .
            {files > 0 &&
              ` The ${files} file${files === 1 ? "" : "s"} and env keys changed on the Server are written back from Git and the Stack's environment.`}{" "}
            Files the repository does not track, such as data and uploads, are
            kept. Compose pulls the images Git declares and may recreate
            services.
          </p>
          {stack.configuration.workingDirectory && (
            <p className="muted">
              Written in place in {stack.configuration.workingDirectory}.
            </p>
          )}
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              Cancel
            </button>
            <Button
              busyLabel="Redeploying…"
              type="button"
              className="primary"
              onClick={() => redeploy()}
            >
              Redeploy
            </Button>
          </div>
        </Modal>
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
            <button
              type="button"
              className={drifted ? "primary" : ""}
              disabled={!summary}
              onClick={() => setConfirm(true)}
            >
              <Upload size={15} aria-hidden="true" />
              Redeploy from Git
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
