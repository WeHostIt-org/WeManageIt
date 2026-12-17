import { useEffect, useState } from "react";
import {
  ArrowLeft,
  Download,
  FileSearch,
  RefreshCw,
  ShieldCheck,
  Square,
} from "lucide-react";
import { message } from "../../lib/api";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import { Badge, ErrorBox, Modal, SectionTitle } from "../../components/ui";
import {
  approveRun,
  cancelRun,
  finished,
  loadProjects,
  loadRun,
  linkedRun,
  loadRuns,
  planFileUrl,
  reviewRun,
  showValue,
  stateLabel,
  summaryText,
  triggerLabel,
  type Project,
  type Run,
  type Review,
  type RunDetail,
} from "./api";
import { RunTable } from "./RunTable";
import "./iac.css";

const actionTone: Record<string, string> = {
  create: "good",
  update: "warn",
  replace: "bad",
  delete: "bad",
  read: "neutral",
};
const actionLabel: Record<string, string> = {
  create: "Create",
  update: "Update",
  replace: "Replace",
  delete: "Destroy",
  read: "Read",
};

/** IacRuns lists plan runs, newest first, and shows one run: its output
 * (secrets masked), the resources it would change (sensitive values
 * replaced) and, for holders of the right, its plan file. */
export default function IacRuns() {
  const [runs, setRuns] = useState<Run[] | null>(null),
    [projects, setProjects] = useState<Project[]>([]),
    [project, setProject] = useState(""),
    [open, setOpen] = useState(() => linkedRun(location.hash)),
    [error, setError] = useState("");
  async function load() {
    try {
      setRuns(await loadRuns(project, 100));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 10000);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [project]);
  useEffect(() => {
    loadProjects()
      .then(setProjects)
      .catch(() => setProjects([]));
    const follow = () => setOpen(linkedRun(location.hash));
    window.addEventListener("hashchange", follow);
    return () => window.removeEventListener("hashchange", follow);
  }, []);
  if (open)
    return (
      <RunView
        id={open}
        onBack={() => {
          setOpen("");
          history.replaceState(null, "", "#IaC%20runs");
        }}
      />
    );
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="INFRASTRUCTURE AS CODE"
        title="IaC Runs"
        description="Every plan, newest first. Runs of one project run one at a time."
        action={
          <button onClick={() => void load()}>
            <RefreshCw size={16} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      <div className="iac-toolbar">
        <label htmlFor="iac-run-project">Project</label>
        <select
          id="iac-run-project"
          value={project}
          onChange={(e) => setProject(e.target.value)}
        >
          <option value="">All Projects</option>
          {projects.map((p) => (
            <option key={p.id} value={p.id}>
              {p.name}
            </option>
          ))}
        </select>
      </div>
      {runs === null ? (
        !error && <p className="muted">Loading runs…</p>
      ) : (
        <RunTable
          runs={runs}
          empty="Start a plan from a project's environment, or let a webhook start one."
          onOpen={(r) => {
            history.replaceState(null, "", "#IaC%20runs?run=" + r.id);
            setOpen(r.id);
          }}
        />
      )}
    </section>
  );
}

function RunView({ id, onBack }: { id: string; onBack: () => void }) {
  const [run, setRun] = useState<RunDetail | null>(null),
    [reviewing, setReviewing] = useState(false),
    [error, setError] = useState("");
  async function load() {
    try {
      setRun(await loadRun(id));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 3000);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [id]);
  async function stop() {
    if (
      !(await confirmAction({
        title: "Stop This Run?",
        body: "The plan's container is removed. Nothing has been changed by the plan.",
        confirmLabel: "Stop Run",
      }))
    )
      return;
    try {
      await cancelRun(id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const [label, tone] = run ? stateLabel(run.state) : ["", ""];
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow="IAC RUN"
        title={run ? run.project + " · " + run.environment : "Run"}
        description={run ? triggerLabel(run) : ""}
        action={
          <span className="iac-actions">
            <button onClick={onBack}>
              <ArrowLeft size={16} />
              All Runs
            </button>
            {run && !finished(run) && (
              <button onClick={() => void stop()}>
                <Square size={16} />
                Stop Run
              </button>
            )}
            {run?.trigger === "merge_request" && run.untrusted && (
              <button onClick={() => setReviewing(true)}>
                <FileSearch size={16} />
                Review Commit
              </button>
            )}
          </span>
        }
      />
      <ErrorBox error={error} />
      {run && (
        <>
          <div className="iac-section">
            <span className="iac-tags">
              <Badge tone={tone}>{label}</Badge>
              {run.untrusted ? (
                <Badge tone="warn">Untrusted, No Credentials</Badge>
              ) : (
                run.credentialsGiven && (
                  <Badge tone="neutral">Credential Used</Badge>
                )
              )}
              {run.approvedBy && (
                <Badge tone="good">Approved by {run.approvedBy}</Badge>
              )}
            </span>
            <dl className="iac-values">
              <div>
                <dt>Commit</dt>
                <dd>
                  <code>{run.commit || "Branch head"}</code>
                </dd>
              </div>
              <div>
                <dt>Queued</dt>
                <dd>{formatDateTime(run.createdAt)}</dd>
              </div>
              <div>
                <dt>Finished</dt>
                <dd>{run.finishedAt ? formatDateTime(run.finishedAt) : "—"}</dd>
              </div>
              <div>
                <dt>Plan</dt>
                <dd>
                  {run.state === "planned" || run.state === "no_changes"
                    ? summaryText(run.summary)
                    : "—"}
                </dd>
              </div>
            </dl>
            <ErrorBox error={run.error} />
            {run.planFile && (
              <p>
                <a href={planFileUrl(run.id)} download>
                  <Download size={16} aria-hidden="true" /> Download Plan File
                </a>{" "}
                Kept until{" "}
                {run.planExpires
                  ? formatDateTime(run.planExpires)
                  : "it expires"}
                . It can hold secret values; downloads need their own right and
                are audited.
              </p>
            )}
          </div>
          {(run.changes?.length ?? 0) > 0 && (
            <div className="iac-section">
              <header>
                <h3>Resource Changes</h3>
              </header>
              {run.truncated && (
                <p className="help-text">
                  The plan has more changes than are kept; the first 1,000 are
                  shown.
                </p>
              )}
              <ul className="iac-changes">
                {run.changes!.map((c) => (
                  <li key={c.address}>
                    <details>
                      <summary>
                        <Badge tone={actionTone[c.action] ?? "neutral"}>
                          {actionLabel[c.action] ?? c.action}
                        </Badge>
                        <code>{c.address}</code>
                        {c.importing && <Badge tone="neutral">Import</Badge>}
                      </summary>
                      <div className="iac-values">
                        <div>
                          <h4>Before</h4>
                          <pre className="iac-output">
                            {showValue(c.before) || "—"}
                          </pre>
                        </div>
                        <div>
                          <h4>After</h4>
                          <pre className="iac-output">
                            {showValue(c.after) || "—"}
                          </pre>
                        </div>
                      </div>
                    </details>
                  </li>
                ))}
              </ul>
            </div>
          )}
          {(run.outputs?.length ?? 0) > 0 && (
            <div className="iac-section">
              <header>
                <h3>Outputs</h3>
              </header>
              <ul className="iac-changes">
                {run.outputs!.map((o) => (
                  <li key={o.name}>
                    <code>{o.name}</code>{" "}
                    {o.sensitive ? (
                      <Badge tone="neutral">Sensitive</Badge>
                    ) : (
                      <span>{showValue(o.after)}</span>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
          <div className="iac-section">
            <header>
              <h3>Output</h3>
            </header>
            <pre className="iac-output" tabIndex={0} aria-label="Run output">
              {run.output || "No output yet."}
            </pre>
          </div>
        </>
      )}
      {reviewing && run && (
        <ReviewDialog
          run={run}
          onClose={() => setReviewing(false)}
          onApproved={(next) => {
            setReviewing(false);
            history.replaceState(null, "", "#IaC%20runs?run=" + next);
            window.dispatchEvent(new HashChangeEvent("hashchange"));
          }}
        />
      )}
    </section>
  );
}

/** ReviewDialog shows what an untrusted merge request plan's commit
 * changes against the branch, and lets someone who may approve it plan
 * that exact commit with Credentials. Approving asks for a recent sign-in. */
function ReviewDialog({
  run,
  onClose,
  onApproved,
}: {
  run: Run;
  onClose: () => void;
  onApproved: (run: string) => void;
}) {
  const [review, setReview] = useState<Review | null>(null),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  useEffect(() => {
    reviewRun(run.id)
      .then(setReview)
      .catch((e) => setError(message(e)));
  }, [run.id]);
  async function approve() {
    if (!review) return;
    setBusy(true);
    try {
      const next = await approveRun(run.id, review.commit);
      onApproved(next.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const files = review?.files ?? [];
  return (
    <Modal title="Review Commit" onClose={onClose} wide>
      <div className="iac-review">
        <ErrorBox error={error} />
        {!review ? (
          !error && <p className="muted">Comparing with the branch…</p>
        ) : (
          <>
            <p>
              Commit <code>{review.commit}</code> of {run.mergeRequest} against{" "}
              {review.branch}. Approving plans this exact commit with the
              environment&apos;s Credential and secrets, as you. A new commit
              needs a new approval.
            </p>
            <h4>Changed Files</h4>
            {files.length === 0 ? (
              <p>No files differ from the branch.</p>
            ) : (
              <ul className="iac-changes">
                {files.map((f) => (
                  <li key={f.path}>
                    <Badge tone="neutral">{f.status}</Badge>{" "}
                    <code>{f.path}</code>
                    {!f.shown && " (not shown below)"}
                  </li>
                ))}
              </ul>
            )}
            <h4>Changes to Configuration Files</h4>
            <pre className="iac-output" tabIndex={0} aria-label="Diff">
              {review.diff || "No changes to configuration files."}
            </pre>
            {review.truncated && (
              <p className="help-text">
                The diff was cut short. Read the rest at the Git host before
                approving.
              </p>
            )}
            {!review.approvable && review.reason && <p>{review.reason}</p>}
          </>
        )}
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || !review?.approvable}
            onClick={() => void approve()}
          >
            <ShieldCheck size={16} />
            Approve and Plan
          </button>
        </div>
      </div>
    </Modal>
  );
}
