import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { Play, Plus, Save, ShieldAlert, Square, Trash2 } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { ErrorBox, Field, Modal } from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import {
  ExecutionState,
  TargetPicker,
  when,
  type EdgeJob,
  type EdgeRun,
  type Group,
} from "./shared";
import { shownZone } from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

const blank = (): Partial<EdgeJob> => ({
  name: "",
  description: "",
  script: "uptime\ndf -h /",
  image: "alpine:3.22",
  hostAccess: false,
  groupIds: [],
  environmentIds: [],
  schedule: "",
  timezone: shownZone() || "UTC",
  enabled: true,
  timeoutSeconds: 600,
  version: 0,
});

export default function EdgeJobs({
  jobs,
  groups,
  environments,
  admin,
  onChanged,
}: {
  jobs: EdgeJob[];
  groups: Group[];
  environments: Environment[];
  admin: boolean;
  onChanged: () => void;
}) {
  const [selected, setSelected] = useState(""),
    [draft, setDraft] = useState<Partial<EdgeJob> | null>(null),
    [runs, setRuns] = useState<EdgeRun[] | null>(null),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [job, setJob] = useState("");
  const j = jobs.find((x) => x.id === selected) ?? jobs[0];
  async function loadRuns(id: string) {
    try {
      setRuns(await api<EdgeRun[]>(`/fleets/edge-jobs/${id}/runs`));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    setRuns(null);
    setError("");
    if (j) void loadRuns(j.id);
  }, [j?.id]);
  // Follow a run while its executions are unfinished.
  useEffect(() => {
    if (
      !j ||
      !runs?.some((r) =>
        r.targets.some((t) => t.state === "pending" || t.state === "running"),
      )
    )
      return;
    const t = setTimeout(() => void loadRuns(j.id), 3000);
    return () => clearTimeout(t);
  }, [runs, j?.id]);
  useLive(
    j
      ? [
          `api:/fleets/edge-jobs/${j.id}`,
          "api:/fleets/edge-runs",
          ...(job ? [`job:${job}`] : []),
        ]
      : [],
    () => j && loadRuns(j.id),
  );
  async function run() {
    if (!j) return;
    setBusy(true);
    setError("");
    try {
      await api(`/fleets/edge-jobs/${j.id}/run`, "POST");
      await loadRuns(j.id);
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function cancel(id: string) {
    try {
      await api(`/fleets/edge-runs/${id}/cancel`, "POST");
      if (j) await loadRuns(j.id);
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <div className="tab-panel">
      <section className="rpanel" aria-labelledby="edge-jobs-title">
        <header>
          <h2 id="edge-jobs-title">Edge Jobs</h2>
          {admin && (
            <button className="primary" onClick={() => setDraft(blank())}>
              <Plus size={16} aria-hidden />
              New Edge Job
            </button>
          )}
        </header>
        {jobs.length === 0 ? (
          <div className="quiet-state">
            <strong>No Edge jobs</strong>
            <HelpTip doc="fleets" section="Edge jobs">
              Run a script across selected servers, now or on a schedule.
            </HelpTip>
          </div>
        ) : (
          <div className="table-scroll" tabIndex={0} aria-label="Edge jobs">
            <table>
              <thead>
                <tr>
                  <th scope="col">Job</th>
                  <th scope="col">Schedule</th>
                  <th scope="col">Last run</th>
                </tr>
              </thead>
              <tbody>
                {jobs.map((x) => (
                  <tr key={x.id}>
                    <th scope="row">
                      <button
                        className="row-link"
                        onClick={() => setSelected(x.id)}
                      >
                        {x.name}
                      </button>
                      {x.hostAccess && (
                        <span className="kind-tag">Host access</span>
                      )}
                      {x.description && (
                        <span className="row-detail">{x.description}</span>
                      )}
                    </th>
                    <td>
                      {x.schedule ? (
                        <>
                          <code>{x.schedule}</code> {x.timezone}
                          <span className="row-detail">
                            {x.enabled ? "Next " + when(x.nextRun) : "Paused"}
                          </span>
                        </>
                      ) : (
                        "On demand"
                      )}
                    </td>
                    <td>
                      {x.lastRun ? (
                        <>
                          {when(x.lastRun.startedAt)}
                          <span className="row-detail">
                            {Object.entries(x.lastRun.summary)
                              .map(([k, n]) => `${n} ${k}`)
                              .join(" · ")}
                          </span>
                        </>
                      ) : (
                        "Never"
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {j && (
        <section className="rpanel" aria-labelledby="edge-job-detail">
          <header>
            <h2 id="edge-job-detail">{j.name}</h2>
            <div className="rpanel-aside">
              {admin && <button onClick={() => setDraft(j)}>Edit</button>}
              <button
                className="primary"
                disabled={busy}
                onClick={() => void run()}
              >
                <Play size={16} aria-hidden />
                {busy ? "Starting…" : "Run Now"}
              </button>
            </div>
          </header>
          <ErrorBox error={error} />
          <div className="rpanel-body">
            <dl className="facts">
              <div>
                <dt>Runs in</dt>
                <dd>
                  {j.hostAccess
                    ? "The host (privileged, host namespaces, chroot)"
                    : "A container of " + j.image}
                </dd>
              </div>
              <div>
                <dt>Timeout</dt>
                <dd>{Math.round(j.timeoutSeconds / 60)} min</dd>
              </div>
              <div>
                <dt>Updated</dt>
                <dd>
                  {when(j.updatedAt)} by {j.updatedBy || "—"}
                </dd>
              </div>
            </dl>
            {admin && (
              <details className="fleet-script">
                <summary>Script</summary>
                <pre>{j.script}</pre>
              </details>
            )}
          </div>
          {runs === null ? (
            <LoadingPlaceholder label="Loading runs…" inset />
          ) : runs.length === 0 ? (
            <p className="panel-note">Not run yet.</p>
          ) : (
            <ol className="edge-runs">
              {runs.map((r) => (
                <li key={r.id}>
                  <div className="edge-run-head">
                    <strong>{when(r.startedAt)}</strong>
                    <span className="muted">
                      {r.trigger === "schedule"
                        ? "Scheduled"
                        : "Run by " + r.actor}
                    </span>
                    {r.targets.some(
                      (t) => t.state === "pending" || t.state === "running",
                    ) && (
                      <button onClick={() => void cancel(r.id)}>
                        <Square size={14} aria-hidden />
                        Cancel Unfinished
                      </button>
                    )}
                  </div>
                  <ul>
                    {r.targets.map((t) => (
                      <li key={t.environmentId}>
                        <span>{t.environment}</span>
                        {t.executionId && admin ? (
                          <button
                            className="row-link"
                            onClick={() => setJob(t.executionId!)}
                          >
                            <ExecutionState state={t.state} />
                          </button>
                        ) : (
                          <ExecutionState state={t.state} />
                        )}
                        {t.problem && (
                          <small className="muted">{t.problem}</small>
                        )}
                      </li>
                    ))}
                  </ul>
                </li>
              ))}
            </ol>
          )}
        </section>
      )}
      {draft && (
        <EdgeJobEditor
          draft={draft}
          groups={groups}
          environments={environments}
          onClose={() => setDraft(null)}
          onSaved={(id) => {
            setDraft(null);
            setSelected(id);
            onChanged();
          }}
        />
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </div>
  );
}

function EdgeJobEditor({
  draft: initial,
  groups,
  environments,
  onClose,
  onSaved,
}: {
  draft: Partial<EdgeJob>;
  groups: Group[];
  environments: Environment[];
  onClose: () => void;
  onSaved: (id: string) => void;
}) {
  const [draft, setDraft] = useState(initial),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [confirm, setConfirm] = useState(false);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const {
        id,
        lastRun: _l,
        nextRun: _n,
        updatedAt: _u,
        updatedBy: _b,
        ...body
      } = draft as EdgeJob;
      const saved = await api<EdgeJob>(
        id ? "/fleets/edge-jobs/" + id : "/fleets/edge-jobs",
        id ? "PUT" : "POST",
        body,
      );
      onSaved(saved.id);
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    try {
      await api("/fleets/edge-jobs/" + draft.id, "DELETE");
      onSaved("");
    } catch (err) {
      setError(message(err));
    }
  }
  return (
    <Modal
      title={draft.id ? "Edit Edge Job" : "New Edge Job"}
      onClose={onClose}
      wide
    >
      <form onSubmit={save} className="fleet-form">
        <ErrorBox error={error} />
        <Field label="Name">
          <input
            value={draft.name}
            required
            maxLength={80}
            onChange={(e) => setDraft({ ...draft, name: e.target.value })}
          />
        </Field>
        <Field label="Description">
          <input
            value={draft.description}
            maxLength={500}
            onChange={(e) =>
              setDraft({ ...draft, description: e.target.value })
            }
          />
        </Field>
        <TargetPicker
          groups={groups}
          environments={environments}
          groupIds={draft.groupIds ?? []}
          environmentIds={draft.environmentIds ?? []}
          only={(e) => e.kind !== "kubernetes"}
          onChange={(groupIds, environmentIds) =>
            setDraft({ ...draft, groupIds, environmentIds })
          }
        />
        <Field
          helpDoc="fleets"
          label="Script"
          hint="Runs with sh -c. Its output and exit status become each server's execution."
        >
          <textarea
            rows={8}
            spellCheck={false}
            className="mono"
            value={draft.script}
            required
            onChange={(e) => setDraft({ ...draft, script: e.target.value })}
          />
        </Field>
        <label className="check">
          <input
            type="checkbox"
            checked={draft.hostAccess}
            onChange={(e) =>
              setDraft({ ...draft, hostAccess: e.target.checked })
            }
          />
          Run on the host
        </label>
        {draft.hostAccess ? (
          <p className="fleet-warning" role="note">
            <ShieldAlert size={16} aria-hidden />
            The script runs as root in the host's filesystem, process and
            network namespaces, through a privileged container. Use it for host
            maintenance only.
          </p>
        ) : (
          <Field
            helpDoc="fleets"
            label="Image"
            hint="The container the script runs in, pulled when the server lacks it."
          >
            <input
              value={draft.image}
              required
              onChange={(e) => setDraft({ ...draft, image: e.target.value })}
            />
          </Field>
        )}
        <div className="form-grid">
          <Field
            label="Schedule"
            keepHint
            hint="Optional five-field cron expression, such as 0 3 * * *, or @daily."
          >
            <input
              value={draft.schedule}
              placeholder="On demand only"
              onChange={(e) => setDraft({ ...draft, schedule: e.target.value })}
            />
          </Field>
          <Field label="Time zone">
            <input
              value={draft.timezone}
              onChange={(e) => setDraft({ ...draft, timezone: e.target.value })}
            />
          </Field>
        </div>
        <div className="form-grid">
          <label className="check">
            <input
              type="checkbox"
              checked={draft.enabled}
              onChange={(e) =>
                setDraft({ ...draft, enabled: e.target.checked })
              }
            />
            Schedule enabled
          </label>
          <Field label="Timeout (seconds)">
            <input
              type="number"
              min={10}
              max={86400}
              value={draft.timeoutSeconds}
              onChange={(e) =>
                setDraft({ ...draft, timeoutSeconds: Number(e.target.value) })
              }
            />
          </Field>
        </div>
        <div className="form-actions">
          {draft.id &&
            (confirm ? (
              <button
                type="button"
                className="danger"
                onClick={() => void remove()}
              >
                Delete {draft.name} and Its History
              </button>
            ) : (
              <button type="button" onClick={() => setConfirm(true)}>
                <Trash2 size={16} aria-hidden />
                Delete
              </button>
            ))}
          <button type="button" onClick={onClose}>
            Cancel
          </button>
          <button className="primary" disabled={busy}>
            <Save size={16} aria-hidden />
            {busy ? "Saving…" : "Save Edge Job"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
