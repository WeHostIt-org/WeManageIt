import { useEffect, useState } from "react";
import {
  ArrowLeft,
  Download,
  FileSearch,
  Play,
  RefreshCw,
  ShieldCheck,
  Square,
} from "lucide-react";
import { message } from "../../lib/api";
import { poll } from "../../lib/poll";
import { formatDateTime } from "../../lib/datetime";
import { confirmAction } from "../../components/ConfirmDialog";
import {
  Badge,
  ErrorBox,
  Modal,
  SectionTitle,
  TableWrap,
} from "../../components/ui";
import {
  applicable,
  approvalText,
  approveRun,
  cancelRun,
  requestApply,
  finished,
  loadProjects,
  loadRun,
  linkedRun,
  loadRuns,
  planFileUrl,
  playbook,
  reviewRun,
  runSummary,
  showValue,
  stateLabel,
  triggerLabel,
  overridesText,
  hostAccessLabel,
  costChange,
  loadRunPolicies,
  policiesBlock,
  policyLabel,
  type PolicyResult,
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

/** IacRuns lists plan and apply runs, newest first, and shows one run:
 * its output (secrets masked), the resources it changes (sensitive values
 * replaced), for holders of the right its plan file, and the applies of a
 * plan with their Approvals. */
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
        description="Every plan and apply, newest first. Runs of one project run one at a time."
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
    [applying, setApplying] = useState(false),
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
  const isApply = run?.kind === "apply";
  const isPlaybook = !!run && playbook(run);
  async function stop() {
    if (
      !(await confirmAction(
        isApply
          ? {
              title: "Cancel This Apply?",
              body: "Its Approval is closed and nothing is applied. The plan can be asked for again while its plan file is kept.",
              confirmLabel: "Cancel Apply",
            }
          : {
              title: "Stop This Run?",
              body: "The plan's container is removed. Nothing has been changed by the plan.",
              confirmLabel: "Stop Run",
            },
      ))
    )
      return;
    try {
      await cancelRun(id);
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  const [label, tone] = run ? stateLabel(run.state, run.tool) : ["", ""];
  const open = (next: string) => {
    history.replaceState(null, "", "#IaC%20runs?run=" + next);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  };
  return (
    <section className="iac-page">
      <SectionTitle
        helpDoc="iac"
        eyebrow={
          isPlaybook
            ? isApply
              ? "Playbook Run"
              : "Playbook Check"
            : isApply
              ? "IaC Apply"
              : "IaC Run"
        }
        title={run ? run.project + " · " + run.environment : "Run"}
        description={run ? triggerLabel(run) : ""}
        action={
          <span className="iac-actions">
            <button onClick={onBack}>
              <ArrowLeft size={16} />
              All Runs
            </button>
            {run && !finished(run) && !(isApply && run.state === "running") && (
              <button onClick={() => void stop()}>
                <Square size={16} />
                {isApply ? "Cancel Apply" : "Stop Run"}
              </button>
            )}
            {run && applicable(run) && (
              <button className="primary" onClick={() => setApplying(true)}>
                <Play size={16} />
                {isPlaybook ? "Ask to Run Playbook" : "Ask for Apply"}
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
      {run?.autoscaleWarning && (
        <p className="iac-warning" role="alert">
          <strong>{run.autoscaleWarning}.</strong> It is applied only with the
          environment's name typed.
        </p>
      )}
      {run && (
        <>
          <div className="iac-section">
            {!!run.overrides && Object.keys(run.overrides).length > 0 && (
              <p className="iac-sub">Set for this run: {overridesText(run)}</p>
            )}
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
              {isApply && <Badge tone="neutral">{approvalText(run)}</Badge>}
              {isPlaybook && !isApply && hostAccessLabel(run) && (
                <Badge tone={run.hostAccess === "none" ? "warn" : "neutral"}>
                  {hostAccessLabel(run)}
                </Badge>
              )}
            </span>
            {isPlaybook && !isApply && run.hostAccess === "none" && (
              <p>
                This check connected to no host: it checked the playbook&apos;s
                syntax and listed its hosts and tasks. What the playbook changes
                is not known.
              </p>
            )}
            {isPlaybook &&
              !isApply &&
              run.hostAccess === "login" &&
              run.state === "waiting" && (
                <p>
                  This Check On Hosts waits for its Approvals on{" "}
                  <a href="#Approvals">Approvals</a>. A check connects to the
                  hosts, gathers facts and runs tasks marked to run in check
                  mode.
                </p>
              )}
            {isApply && run.state === "waiting" && (
              <p>
                This apply waits for its Approvals on{" "}
                <a href="#Approvals">Approvals</a>. It then runs exactly the
                plan file that was approved, once, inside the Change Calendar.
              </p>
            )}
            {run.state === "outcome_unknown" && (
              <p className="iac-unknown">
                The apply may have changed resources, but how it ended is not
                known. It is never run again by itself. Check the resources at
                the provider, then plan again; with built-in state, upload the
                state the provider shows or unlock the state on the environment
                first.
              </p>
            )}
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
                <dt>{isPlaybook ? "Check" : "Plan"}</dt>
                <dd>
                  {run.state === "failed" || run.state === "cancelled"
                    ? "—"
                    : runSummary(run)}
                </dd>
              </div>
              {run.limit && (
                <div>
                  <dt>Hosts</dt>
                  <dd>
                    <code>{run.limit}</code>
                  </dd>
                </div>
              )}
              {run.tags && (
                <div>
                  <dt>Tags</dt>
                  <dd>
                    <code>{run.tags}</code>
                  </dd>
                </div>
              )}
              {run.stateSerial >= 0 && (
                <div>
                  <dt>State Serial</dt>
                  <dd>{run.stateSerial}</dd>
                </div>
              )}
              {isApply && run.planRunId && (
                <div>
                  <dt>Plan Run</dt>
                  <dd>
                    <button
                      className="link-button"
                      onClick={() => open(run.planRunId!)}
                    >
                      Open Plan
                    </button>
                  </dd>
                </div>
              )}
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
          {run.cost && <CostSection run={run} />}
          <PolicySection run={run} />
          {(run.applies?.length ?? 0) > 0 && (
            <div className="iac-section">
              <header>
                <h3>Applies</h3>
              </header>
              <ul className="iac-changes">
                {run.applies!.map((a) => {
                  const [l, t] = stateLabel(a.state, a.tool);
                  return (
                    <li key={a.id}>
                      <Badge tone={t}>{l}</Badge>{" "}
                      <button
                        className="link-button"
                        onClick={() => open(a.id)}
                      >
                        Asked by {a.startedBy}, {formatDateTime(a.createdAt)}
                      </button>{" "}
                      <span className="muted">{approvalText(a)}</span>
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
          {(run.tasks?.length ?? 0) > 0 && (
            <div className="iac-section">
              <header>
                <h3>Failures and Changes by Task</h3>
              </header>
              <ul className="iac-changes">
                {run.tasks!.map((g, i) => (
                  <li key={i}>
                    <Badge tone={g.status === "changed" ? "warn" : "bad"}>
                      {g.status === "changed"
                        ? "Changed"
                        : g.status === "unreachable"
                          ? "Unreachable"
                          : "Failed"}
                    </Badge>{" "}
                    <strong>{g.task || "Connecting"}</strong>{" "}
                    <span>
                      on {g.hosts.join(", ")}
                      {g.more > 0 ? ` and ${g.more} more` : ""}
                    </span>
                    {g.message && <pre className="iac-output">{g.message}</pre>}
                  </li>
                ))}
              </ul>
            </div>
          )}
          {(run.hosts?.length ?? 0) > 0 && (
            <div className="iac-section">
              <header>
                <h3>Hosts</h3>
              </header>
              <TableWrap label="Hosts">
                <table className="iac-table">
                  <thead>
                    <tr>
                      <th scope="col">Host</th>
                      <th scope="col">OK</th>
                      <th scope="col">Changed</th>
                      <th scope="col">Failed</th>
                      <th scope="col">Unreachable</th>
                      <th scope="col">Skipped</th>
                    </tr>
                  </thead>
                  <tbody>
                    {run.hosts!.map((h) => (
                      <tr key={h.host}>
                        <td>
                          <code>{h.host}</code>
                        </td>
                        <td>{h.ok}</td>
                        <td>{h.changed}</td>
                        <td>
                          {h.failed > 0 ? (
                            <Badge tone="bad">{h.failed}</Badge>
                          ) : (
                            0
                          )}
                        </td>
                        <td>
                          {h.unreachable > 0 ? (
                            <Badge tone="bad">{h.unreachable}</Badge>
                          ) : (
                            0
                          )}
                        </td>
                        <td>{h.skipped}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            </div>
          )}
          {(run.changes?.length ?? 0) > 0 && (
            <div className="iac-section">
              <header>
                <h3>Resource Changes</h3>
              </header>
              {(run.summary.deferred ?? 0) > 0 && (
                <p className="iac-warning" role="note">
                  <strong>Values Decided at Apply.</strong> Changes marked so
                  have values the saved plan does not bind.
                </p>
              )}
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
                        {c.unknown && (
                          <Badge tone="warn">Values Decided at Apply</Badge>
                        )}
                      </summary>
                      {(c.operations?.length ||
                        c.options?.length ||
                        c.reason) && (
                        <p className="help-text">
                          {c.operations?.length
                            ? `Operations: ${c.operations.join(", ")}. `
                            : ""}
                          {c.options?.length
                            ? `Options: ${c.options.join(", ")}. `
                            : ""}
                          {c.reason ?? ""}
                        </p>
                      )}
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
      {applying && run && (
        <ApplyDialog
          run={run}
          onClose={() => setApplying(false)}
          onAsked={(next) => {
            setApplying(false);
            open(next);
          }}
        />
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

/** ApplyDialog asks for an apply of a plan: it waits for the environment's
 * Approvals and then runs exactly this plan file. A plan that destroys
 * needs the environment's name typed. Asking needs a recent sign-in. */
function ApplyDialog({
  run,
  onClose,
  onAsked,
}: {
  run: Run;
  onClose: () => void;
  onAsked: (run: string) => void;
}) {
  const [confirm, setConfirm] = useState(""),
    [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  const destroys = run.summary.destroy > 0;
  // An autoscale plan whose changes do not go the way its pool asked
  // needs the same typed confirmation as a destroy.
  const mustConfirm = destroys || !!run.autoscaleWarning;
  const isPlaybook = playbook(run);
  async function ask() {
    setBusy(true);
    try {
      const next = await requestApply(run.id, confirm);
      onAsked(next.id);
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal
      title={isPlaybook ? "Ask to Run Playbook" : "Ask for Apply"}
      onClose={onClose}
      medium
    >
      <div className="iac-review">
        <ErrorBox error={error} />
        {isPlaybook ? (
          <>
            <p>
              Run the playbook of {run.project} in {run.environment} on the
              hosts this check ran on{run.limit ? ` (${run.limit})` : ""}:{" "}
              {runSummary(run)}.
            </p>
            <p>
              The run waits for the environment&apos;s Approvals, then runs the
              checked commit inside the Change Calendar. If the commit, a
              variable, the hosts or the runner image changes first, nothing
              runs and a new check is needed.
            </p>
          </>
        ) : (
          <>
            <p>
              Apply the plan of {run.project} in {run.environment}:{" "}
              {runSummary(run)}.
            </p>
            <p>
              The apply waits for the environment&apos;s Approvals, then runs
              exactly this plan file inside the Change Calendar. If the commit,
              a variable, the Credential, the runner image or the state changes
              first, nothing is applied and a new plan is needed.
            </p>
          </>
        )}
        {(run.summary.deferred ?? 0) > 0 && (
          <p className="iac-warning" role="alert">
            <strong>Values Decided at Apply.</strong> {run.summary.deferred}{" "}
            {run.summary.deferred === 1 ? "change has" : "changes have"} values
            the saved plan does not bind: they are decided when the update runs.
          </p>
        )}
        {run.autoscaleWarning && (
          <p className="iac-warning" role="alert">
            <strong>{run.autoscaleWarning}.</strong> Check the plan's changes
            before you apply it.
          </p>
        )}
        {mustConfirm && (
          <div className="field">
            <label htmlFor="iac-apply-confirm">
              {destroys
                ? `This plan destroys ${run.summary.destroy} ${run.summary.destroy === 1 ? "resource" : "resources"}.`
                : "This autoscale plan does not go the way its pool asked."}{" "}
              Type <strong>{run.environment}</strong> to confirm.
            </label>
            <input
              id="iac-apply-confirm"
              value={confirm}
              autoComplete="off"
              onChange={(e) => setConfirm(e.target.value)}
            />
          </div>
        )}
        <div className="iac-actions">
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button
            className="primary"
            disabled={busy || (mustConfirm && confirm !== run.environment)}
            onClick={() => void ask()}
          >
            <Play size={16} />
            {isPlaybook ? "Ask to Run Playbook" : "Ask for Apply"}
          </button>
        </div>
      </div>
    </Modal>
  );
}

/** CostSection shows a plan's estimated monthly cost. */
function CostSection({ run }: { run: Run }) {
  const c = run.cost!;
  return (
    <div className="iac-section">
      <header>
        <h3>Cost Estimate</h3>
      </header>
      <dl className="iac-values">
        <div>
          <dt>Monthly After the Plan</dt>
          <dd>
            {c.monthly} {c.currency}
          </dd>
        </div>
        <div>
          <dt>Monthly Before</dt>
          <dd>
            {c.past} {c.currency}
          </dd>
        </div>
        <div>
          <dt>Change</dt>
          <dd>{costChange(c)}</dd>
        </div>
      </dl>
      {c.resources.length > 0 && (
        <TableWrap label="Costliest resources">
          <table className="iac-table">
            <thead>
              <tr>
                <th scope="col">Resource</th>
                <th scope="col">Monthly</th>
              </tr>
            </thead>
            <tbody>
              {c.resources.map((r) => (
                <tr key={r.name}>
                  <td>
                    <code>{r.name}</code>
                  </td>
                  <td>
                    {r.monthly} {c.currency}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
      <p className="help-text">
        An estimate from the runner image&apos;s infracost.
        {c.unsupported > 0 &&
          ` ${c.unsupported} resources could not be priced and are left out.`}
      </p>
    </div>
  );
}

/** PolicySection shows a plan's policy verdicts: a failing enforced policy
 * blocks its apply unless an administrator waived it for the environment. */
function PolicySection({ run }: { run: Run }) {
  const [list, setList] = useState<PolicyResult[] | null>(null);
  useEffect(() => {
    if (run.state === "queued" || run.state === "running") return;
    loadRunPolicies(run.id)
      .then(setList)
      .catch(() => setList(null));
  }, [run.id, run.state]);
  if (!list || list.length === 0) return null;
  return (
    <div className="iac-section">
      <header>
        <h3>Policies</h3>
      </header>
      {policiesBlock(list) && (
        <p className="iac-unknown" role="note">
          Failing policies block the apply. Change the configuration and plan
          again, or ask an administrator to waive a failing policy of theirs for
          this environment on IaC Policies. Repository policies and
          configuration scans are never waived.
        </p>
      )}
      <ul className="iac-changes">
        {list.map((r) => {
          const [l, t] = policyLabel(r);
          return (
            <li key={r.source + r.name}>
              <Badge tone={t}>{l}</Badge> <strong>{r.name}</strong>{" "}
              <small className="iac-sub">
                {r.source === "repository"
                  ? "Repository"
                  : r.source === "scanner"
                    ? "Configuration Scan"
                    : "Administrator"}
                {r.waivedUntil &&
                  ` · Waived until ${formatDateTime(r.waivedUntil)}`}
              </small>
              {r.messages.length > 0 && (
                <ul>
                  {r.messages.map((m) => (
                    <li key={m}>{m}</li>
                  ))}
                </ul>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
