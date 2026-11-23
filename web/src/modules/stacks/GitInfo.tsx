import { LoadingPlaceholder } from "../../components/Skeleton";
import { Button } from "../../components/Button";
// A Git Stack's Info: the commit deployed and the branch's latest, its
// Compose and env files at both, and the containers its services run.
import { useEffect, useState, type ReactNode } from "react";
import { ExternalLink, RefreshCw, Upload } from "lucide-react";
import { api, message, type Container, type Stack } from "../../lib/api";
import { ErrorBox, Modal } from "../../components/ui";
import { Ago, Facts, Panel, Status } from "../../components/workspace";
import { JobDialog } from "../jobs/JobDialog";
import { useLive } from "../../lib/live";
import { diffLines } from "./gitdiff";
import GitDrift from "./GitDrift";

export type CommitInfo = {
  sha: string;
  message: string;
  author: string;
  time: string;
  url?: string;
};
export type StackFile = {
  path: string;
  kind: "compose" | "env";
  deployed: string | null;
  latest: string | null;
  deployedError?: string;
  latestError?: string;
};
export type StackGitInfo = {
  repository: string;
  url: string;
  branch: string;
  pinned?: string;
  runDirectory: string;
  deployed: CommitInfo | null;
  latest: CommitInfo | null;
  behind: number;
  unknown: boolean;
  deployedBy?: string;
  deployedAt?: string;
  files: StackFile[];
  revealed: boolean;
  fetchedAt: string;
  deployments: DeployRecord[];
};
type ServiceRow = {
  name: string;
  state: string;
  ignored: boolean;
  containers: (Container & { ImageID?: string; Digests?: string[] })[];
};

const short = (sha?: string) => sha?.slice(0, 12) ?? "";

// highlight colours YAML and env files: comments, keys and quoted values.
export function highlight(text: string): ReactNode[] {
  return text.split("\n").map((line, i) => {
    const comment = line.match(/^(\s*)(#.*)$/);
    if (comment)
      return (
        <span key={i} className="code-line">
          {comment[1]}
          <span className="tok-comment">{comment[2]}</span>
        </span>
      );
    const pair = line.match(/^(\s*-?\s*)([A-Za-z0-9_.\-"']+)(\s*[:=])(.*)$/);
    if (pair)
      return (
        <span key={i} className="code-line">
          {pair[1]}
          <span className="tok-key">{pair[2]}</span>
          {pair[3]}
          <span
            className={/^\s*["']/.test(pair[4]) ? "tok-string" : "tok-value"}
          >
            {pair[4]}
          </span>
        </span>
      );
    return (
      <span key={i} className="code-line">
        {line}
      </span>
    );
  });
}

function Commit({ commit }: { commit: CommitInfo | null }) {
  if (!commit) return <p className="panel-text">Not deployed yet.</p>;
  return (
    <Facts
      items={[
        [
          "Commit",
          commit.url ? (
            <a key="c" href={commit.url} target="_blank" rel="noreferrer">
              <code>{short(commit.sha)}</code>{" "}
              <ExternalLink size={13} aria-hidden="true" />
            </a>
          ) : (
            <code key="c">{short(commit.sha)}</code>
          ),
        ],
        ["Message", commit.message],
        ["Author", commit.author],
        ["Committed", commit.time ? <Ago key="t" at={commit.time} /> : ""],
      ]}
    />
  );
}

function FileView({ file }: { file: StackFile }) {
  const [view, setView] = useState<"deployed" | "latest" | "diff">("deployed");
  const changed = file.deployed !== file.latest;
  const text = view === "latest" ? file.latest : file.deployed;
  const error = view === "latest" ? file.latestError : file.deployedError;
  const diff =
    view === "diff" ? diffLines(file.deployed ?? "", file.latest ?? "") : null;
  return (
    <section className="git-file" aria-label={file.path}>
      <div className="git-file-heading">
        <h4>
          <code>{file.path}</code>
        </h4>
        <span className="muted small">
          {changed ? "Changed since the deploy" : "Unchanged since the deploy"}
        </span>
        <div
          className="segmented"
          role="group"
          aria-label={`${file.path} view`}
        >
          {(
            [
              ["deployed", "Deployed"],
              ["latest", "Latest"],
              ["diff", "Diff"],
            ] as const
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              className={view === id ? "active" : ""}
              aria-pressed={view === id}
              onClick={() => setView(id)}
            >
              {label}
            </button>
          ))}
        </div>
      </div>
      {view === "diff" ? (
        !changed ? (
          <p className="panel-text">
            No changes between the deployed and the latest commit.
          </p>
        ) : diff ? (
          <pre className="git-code" aria-label={`${file.path} diff`}>
            {diff.map((d, i) => (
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
        ) : (
          <p className="panel-text">This file is too large to compare here.</p>
        )
      ) : text == null ? (
        <p className="panel-text">
          {view === "deployed" && file.latest != null
            ? "Added after the deployed commit; see Latest."
            : view === "latest" && file.deployed != null
              ? "Removed from the branch since the deploy."
              : error || "Not available at this commit."}
        </p>
      ) : (
        <pre
          className="git-code"
          aria-label={`${file.path} at the ${view} commit`}
        >
          {highlight(text)}
        </pre>
      )}
    </section>
  );
}

export type DeployRecord = {
  id: number;
  commit: string;
  branch: string;
  actor: string;
  deployedAt: string;
  files?: { path: string; content: string }[];
  env?: { path: string; content: string }[];
  config?: string;
  rendered: boolean;
};

// DeployedConfig shows what the last deploy ran, as recorded then: the
// configuration the Server rendered, the files and the env keys, and the
// Stack's recent deploys.
function DeployedConfig({ info }: { info: StackGitInfo }) {
  const last = info.deployments[0];
  const [view, setView] = useState<"config" | "files" | "env">(
    last?.rendered ? "config" : "files",
  );
  return (
    <>
      <Panel
        title="Deployed Config"
        meta={
          last ? (
            <>
              <code>{short(last.commit)}</code> by{" "}
              {last.actor || "an automatic run"} <Ago at={last.deployedAt} />
            </>
          ) : undefined
        }
      >
        {!last ? (
          <p className="panel-text">
            No deploy has been recorded yet. The next deploy keeps its files,
            its env keys and the configuration Compose rendered for it.
          </p>
        ) : (
          <>
            <p className="panel-text">
              {last.rendered
                ? "As recorded at the deploy: the configuration docker compose config rendered on the Server just before up, with every environment value masked."
                : "As recorded at the deploy. The Server did not render a configuration for it (its agent predates this), so the files are shown as deployed."}
            </p>
            {info.deployed && last.commit !== info.deployed.sha && (
              <p className="notice">
                This record is for <code>{short(last.commit)}</code>, not the
                deployed commit <code>{short(info.deployed.sha)}</code>.
              </p>
            )}
            <div
              className="segmented"
              role="group"
              aria-label="Deployed config view"
            >
              {(
                [
                  ["config", "Rendered Config"],
                  ["files", "Files"],
                  ["env", "Env Keys"],
                ] as const
              )
                .filter(([id]) => id !== "config" || last.rendered)
                .map(([id, label]) => (
                  <button
                    key={id}
                    type="button"
                    className={view === id ? "active" : ""}
                    aria-pressed={view === id}
                    onClick={() => setView(id)}
                  >
                    {label}
                  </button>
                ))}
            </div>
            {view === "config" && last.config ? (
              <pre className="git-code" aria-label="Rendered configuration">
                {highlight(last.config)}
              </pre>
            ) : (
              (view === "env" ? (last.env ?? []) : (last.files ?? [])).map(
                (f) => (
                  <section
                    key={f.path}
                    className="git-file"
                    aria-label={f.path}
                  >
                    <div className="git-file-heading">
                      <h4>
                        <code>{f.path}</code>
                      </h4>
                    </div>
                    <pre className="git-code">{highlight(f.content)}</pre>
                  </section>
                ),
              )
            )}
            {view === "env" && (last.env ?? []).length === 0 && (
              <p className="panel-text">The deploy used no env files.</p>
            )}
          </>
        )}
      </Panel>
      {info.deployments.length > 0 && (
        <Panel title="Deploy History" meta={`Last ${info.deployments.length}`}>
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Deploy history"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Commit</th>
                  <th scope="col">Branch</th>
                  <th scope="col">Deployed by</th>
                  <th scope="col">When</th>
                  <th scope="col">Config</th>
                </tr>
              </thead>
              <tbody>
                {info.deployments.map((d) => (
                  <tr key={d.id}>
                    <td>
                      <code>{short(d.commit)}</code>
                    </td>
                    <td>{d.branch}</td>
                    <td>{d.actor || "Automatic"}</td>
                    <td>
                      <Ago at={d.deployedAt} />
                    </td>
                    <td>{d.rendered ? "Rendered" : "Files only"}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </Panel>
      )}
    </>
  );
}

// GitInfo is the Info tab of a Git Stack's page.
export default function GitInfo({ stack }: { stack: Stack }) {
  const [info, setInfo] = useState<StackGitInfo | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [reveal, setReveal] = useState(false),
    [services, setServices] = useState<ServiceRow[] | null>(null),
    [serviceError, setServiceError] = useState(""),
    [confirm, setConfirm] = useState(false),
    [job, setJob] = useState("");
  async function load(fresh = false, revealed = reveal) {
    setBusy(true);
    setError("");
    try {
      const q = new URLSearchParams();
      if (fresh) q.set("fresh", "true");
      if (revealed) q.set("reveal", "true");
      setInfo(
        await api<StackGitInfo>(
          `/stacks/${stack.id}/git${q.size ? "?" + q : ""}`,
        ),
      );
      setReveal(revealed);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => {
    void load();
    api<{ services: ServiceRow[] }>(`/stacks/${stack.id}/services?digests=true`)
      .then((r) => setServices(r.services))
      .catch((e) => setServiceError(message(e)));
  }, [stack.id, stack.version, stack.gitCommit]);
  // The deployed commit follows the Stack's changes and the deploy it started.
  useLive([`api:/stacks/${stack.id}`, ...(job ? [`job:${job}`] : [])], () =>
    load(),
  );
  async function deploy() {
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
      setJob(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  const compose = info?.files.filter((f) => f.kind === "compose") ?? [];
  const env = info?.files.filter((f) => f.kind === "env") ?? [];
  const state = !info
    ? null
    : !info.deployed
      ? (["unknown", "Not deployed yet"] as const)
      : info.pinned
        ? (["good", `Pinned to ${short(info.pinned)}`] as const)
        : info.latest?.sha === info.deployed.sha
          ? (["good", "Up to date"] as const)
          : info.unknown
            ? ([
                "warn",
                "Behind by more than 500 commits, or not on the branch",
              ] as const)
            : ([
                "warn",
                `${info.behind} commit${info.behind === 1 ? "" : "s"} behind`,
              ] as const);
  return (
    <>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {confirm && (
        <Modal
          title="Deploy the Latest Commit?"
          onClose={() => setConfirm(false)}
        >
          <p>
            This deploys {stack.name} from {info?.branch}, fetching the branch's
            head with its files. It may recreate services and remove orphan
            containers in this project.
          </p>
          <div className="form-actions">
            <button type="button" onClick={() => setConfirm(false)}>
              Cancel
            </button>
            <Button
              busyLabel="Deploying…"
              type="button"
              className="primary"
              onClick={() => deploy()}
            >
              Deploy
            </Button>
          </div>
        </Modal>
      )}
      <ErrorBox error={error} />
      <GitDrift stack={stack} />
      <div className="workspace-columns">
        <Panel
          title="Deployed"
          meta={
            info?.deployedAt ? (
              <>
                by {info.deployedBy} <Ago at={info.deployedAt} />
              </>
            ) : undefined
          }
        >
          {!info ? (
            <p className="panel-text">{busy ? "Fetching from Git…" : ""}</p>
          ) : (
            <>
              <Facts
                items={[
                  ["Repository", info.repository],
                  ["Branch", info.branch],
                  [
                    "Run directory",
                    <code key="d">
                      {info.runDirectory || "repository root"}
                    </code>,
                  ],
                ]}
              />
              <Commit commit={info.deployed} />
            </>
          )}
        </Panel>
        <Panel
          title="Latest"
          meta={
            info ? <Ago at={info.fetchedAt} prefix="fetched " /> : undefined
          }
          action={
            <div className="button-row">
              <button
                type="button"
                disabled={busy}
                onClick={() => void load(true)}
              >
                <RefreshCw size={15} aria-hidden="true" />
                Refresh
              </button>
              <button
                type="button"
                className="primary"
                disabled={busy || !info}
                onClick={() => setConfirm(true)}
              >
                <Upload size={15} aria-hidden="true" />
                Deploy
              </button>
            </div>
          }
        >
          {state && (
            <p className="panel-text">
              <Status tone={state[0]}>{state[1]}</Status>
            </p>
          )}
          {info && <Commit commit={info.latest} />}
        </Panel>
      </div>
      <Panel
        title="Compose Files"
        meta={
          info
            ? `${compose.length} file${compose.length === 1 ? "" : "s"}, read-only`
            : undefined
        }
      >
        {compose.length === 0 ? (
          <p className="panel-text">
            {busy ? "Fetching from Git…" : "No Compose files."}
          </p>
        ) : (
          compose.map((f) => <FileView key={f.path} file={f} />)
        )}
      </Panel>
      {info && <DeployedConfig info={info} />}
      {env.length > 0 && (
        <Panel
          title="Env Files"
          meta={
            info?.revealed ? "Values shown" : "Keys only; values are masked"
          }
          action={
            <button
              type="button"
              disabled={busy}
              onClick={() => void load(false, !info?.revealed)}
            >
              {info?.revealed ? "Mask Values" : "Reveal Values"}
            </button>
          }
        >
          <p className="panel-text">
            Env files from the repository, passed to Compose with --env-file.
            The Stack's own environment is under Configuration.
          </p>
          {env.map((f) => (
            <FileView key={f.path + String(info?.revealed)} file={f} />
          ))}
        </Panel>
      )}
      <Panel title="Services" meta="Containers on the Server now">
        {serviceError ? (
          <Status tone="unknown">
            Running state unavailable: {serviceError}
          </Status>
        ) : !services ? (
          <LoadingPlaceholder label="Loading…" />
        ) : services.length === 0 ? (
          <p className="panel-text">
            No containers are running for this Stack.
          </p>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Service containers"
          >
            <table>
              <thead>
                <tr>
                  <th scope="col">Service</th>
                  <th scope="col">Container</th>
                  <th scope="col">Image</th>
                  <th scope="col">Digest in use</th>
                  <th scope="col">Status</th>
                </tr>
              </thead>
              <tbody>
                {services.flatMap((s) =>
                  s.containers.map((c) => (
                    <tr key={c.Id}>
                      <td>{s.name}</td>
                      <td>
                        {c.Names[0]?.replace(/^\//, "") || c.Id.slice(0, 12)}
                      </td>
                      <td>
                        <code>{c.Image}</code>
                      </td>
                      <td>
                        <code title={c.Digests?.join("\n") || c.ImageID}>
                          {c.Digests?.[0]?.split("@")[1]?.slice(0, 19) ||
                            c.ImageID?.slice(0, 19) ||
                            "—"}
                        </code>
                      </td>
                      <td>{c.Status}</td>
                    </tr>
                  )),
                )}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
    </>
  );
}
