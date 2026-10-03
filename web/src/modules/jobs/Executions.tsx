import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw, Settings2, Clock3 } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
export type Job = {
  id: string;
  sequence: number;
  kind: string;
  resource: string;
  label: string;
  actor: string;
  state: "pending" | "running" | "succeeded" | "failed" | "cancelled";
  cancelRequested: boolean;
  interrupted: boolean;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  output?: string;
  parentId?: string;
  stageIndex?: number;
};
type Configuration = {
  concurrency: number;
  timeoutMinutes: number;
  paused: boolean;
};
const active = (job: Job) => job.state === "pending" || job.state === "running";
const tone = (job: Job) =>
  job.interrupted || job.state === "failed"
    ? "bad"
    : job.state === "succeeded"
      ? "good"
      : active(job)
        ? "warn"
        : "neutral";
export function JobDialog({
  id,
  onClose,
}: {
  id: string;
  onClose: () => void;
}) {
  const [job, setJob] = useState<Job | null>(null),
    [children, setChildren] = useState<Job[]>([]),
    [child, setChild] = useState(""),
    [error, setError] = useState(""),
    [confirm, setConfirm] = useState(false),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const result = await api<Job>("/jobs/" + id);
        const steps =
          result.kind === "procedure.run"
            ? await api<Job[]>("/procedures/runs/" + id + "/children")
            : [];
        if (live) {
          setJob(result);
          setChildren(steps);
          setError("");
        }
      } catch (e) {
        if (live) setError(message(e));
      } finally {
        if (live) timer = setTimeout(load, 1500);
      }
    }
    void load();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [id]);
  async function cancel() {
    setBusy(true);
    try {
      await api("/jobs/" + id + "/cancel", "POST");
      setJob(await api<Job>("/jobs/" + id));
      setConfirm(false);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title="Execution progress" onClose={onClose} wide>
      <ErrorBox error={error} />
      {!job ? (
        <p>Loading execution…</p>
      ) : (
        <>
          <div className="job-detail-heading">
            <div>
              <h3>{job.label}</h3>
              <p className="muted">
                {job.kind} · Started by {job.actor}
              </p>
            </div>
            <Badge tone={tone(job)}>
              {job.interrupted
                ? "Interrupted"
                : job.cancelRequested && job.state === "running"
                  ? "Cancelling"
                  : job.state}
            </Badge>
          </div>
          <p className="notice">
            You can close this window or leave the app. Accepted work continues
            on the server. Find it again in Executions.
          </p>
          {job.interrupted && (
            <ErrorBox error="The server stopped during this execution. It was not retried. Inspect the engine before submitting it again." />
          )}
          <div className="job-times">
            <span>Queued: {new Date(job.createdAt).toLocaleString()}</span>
            <span>
              Started:{" "}
              {job.startedAt
                ? new Date(job.startedAt).toLocaleString()
                : "Not started"}
            </span>
            <span>
              Finished:{" "}
              {job.finishedAt ? new Date(job.finishedAt).toLocaleString() : "—"}
            </span>
          </div>
          <pre className="log-output" aria-label="Execution output">
            {job.output ||
              (job.state === "pending"
                ? "Waiting for a worker. The queue may be paused."
                : job.state === "cancelled"
                  ? "Cancelled before execution started."
                  : "Waiting for output…")}
          </pre>
          {children.length > 0 && (
            <section
              className="procedure-children"
              aria-label="Procedure child executions"
            >
              <h3>Stage executions</h3>
              {children.map((c) => (
                <div className="security-row" key={c.id}>
                  <div>
                    <strong>{c.label}</strong>
                    <small>
                      Stage {(c.stageIndex ?? 0) + 1} · {c.kind} · {c.state}
                    </small>
                  </div>
                  <button onClick={() => setChild(c.id)}>View operation</button>
                </div>
              ))}
            </section>
          )}
          {active(job) && (
            <div className="form-actions">
              <button
                disabled={busy || job.cancelRequested}
                onClick={() => setConfirm(true)}
              >
                {job.cancelRequested
                  ? "Cancellation requested"
                  : "Cancel execution"}
              </button>
            </div>
          )}
        </>
      )}
      {confirm && (
        <Modal title="Cancel this execution?" onClose={() => setConfirm(false)}>
          <p>
            Pending work will be removed from the queue. Running work will be
            asked to stop. Engine changes already applied are not rolled back,
            and remote operations may still finish.
          </p>
          <div className="form-actions">
            <button onClick={() => setConfirm(false)}>Keep running</button>
            <button className="danger" disabled={busy} onClick={cancel}>
              Confirm cancellation
            </button>
          </div>
        </Modal>
      )}
      {child && (
        <JobDialog key={child} id={child} onClose={() => setChild("")} />
      )}
    </Modal>
  );
}
export default function Executions() {
  const [jobs, setJobs] = useState<Job[]>([]),
    [state, setState] = useState(""),
    [cursor, setCursor] = useState(0),
    [next, setNext] = useState(0),
    [previous, setPrevious] = useState<number[]>([]),
    [selected, setSelected] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false),
    [config, setConfig] = useState<Configuration | null>(null),
    [savedPaused, setSavedPaused] = useState(false),
    [notice, setNotice] = useState("");
  async function load() {
    try {
      const data = await api<{ items: Job[]; nextCursor: number }>(
        "/jobs?state=" + state + (cursor ? "&before=" + cursor : ""),
      );
      setJobs(data.items);
      setNext(data.nextCursor);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      try {
        const data = await api<{ items: Job[]; nextCursor: number }>(
          "/jobs?state=" + state + (cursor ? "&before=" + cursor : ""),
        );
        if (live) {
          setJobs(data.items);
          setNext(data.nextCursor);
          setError("");
        }
      } catch (e) {
        if (live) setError(message(e));
      } finally {
        if (live) timer = setTimeout(poll, 2000);
      }
    }
    void poll();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [state, cursor]);
  useEffect(() => {
    void api<Configuration>("/jobs/settings")
      .then((value) => {
        setConfig(value);
        setSavedPaused(value.paused);
      })
      .catch((e) => setError(message(e)));
  }, []);
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    try {
      const saved = await api<Configuration>("/jobs/settings", "PUT", config);
      setConfig(saved);
      setSavedPaused(saved.paused);
      setNotice(
        "Execution settings saved. Running jobs keep their existing time limit.",
      );
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        eyebrow="WORK THAT KEEPS MOVING"
        title="Executions"
        description="Background work, live progress, and a history you can come back to."
        action={
          <button onClick={load}>
            <RefreshCw size={17} />
            Refresh
          </button>
        }
      />
      <ErrorBox error={error} />
      {config && (
        <details className="panel job-settings">
          <summary>
            <Settings2 size={17} />
            Execution settings
            {savedPaused && <Badge tone="warn">Queue paused</Badge>}
          </summary>
          <form onSubmit={save}>
            <div className="form-grid">
              <Field
                label="Concurrent workers"
                hint="Between 1 and 4. Operations on the same resource cannot overlap."
              >
                <input
                  type="number"
                  min={1}
                  max={4}
                  required
                  value={config.concurrency}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      concurrency: Number(e.target.value),
                    })
                  }
                />
              </Field>
              <Field
                label="Execution timeout (minutes)"
                hint="Between 1 and 120. Applies when a pending job starts."
              >
                <input
                  type="number"
                  min={1}
                  max={120}
                  required
                  value={config.timeoutMinutes}
                  onChange={(e) =>
                    setConfig({
                      ...config,
                      timeoutMinutes: Number(e.target.value),
                    })
                  }
                />
              </Field>
            </div>
            <label className="check">
              <input
                type="checkbox"
                checked={config.paused}
                onChange={(e) =>
                  setConfig({ ...config, paused: e.target.checked })
                }
              />
              Pause the queue; let running jobs finish
            </label>
            <button className="primary" disabled={busy}>
              Save execution settings
            </button>
            {notice && (
              <p className="success" role="status">
                {notice}
              </p>
            )}
          </form>
        </details>
      )}
      <div className="toolbar">
        <Clock3 size={18} />
        <select
          aria-label="Execution state"
          value={state}
          onChange={(e) => {
            setState(e.target.value);
            setCursor(0);
            setPrevious([]);
          }}
        >
          <option value="">All states</option>
          {["pending", "running", "succeeded", "failed", "cancelled"].map(
            (s) => (
              <option key={s} value={s}>
                {s}
              </option>
            ),
          )}
        </select>
        <span className="muted small">
          Updates every 2 seconds. No automatic retries.
        </span>
      </div>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th>EXECUTION / RESOURCE</th>
              <th>STATE</th>
              <th>PERSON</th>
              <th>QUEUED</th>
              <th>DETAILS</th>
            </tr>
          </thead>
          <tbody>
            {jobs.map((j) => (
              <tr key={j.id}>
                <td>
                  <strong>{j.label}</strong>
                  <small>{j.kind}</small>
                </td>
                <td>
                  <Badge tone={tone(j)}>
                    {j.interrupted
                      ? "Interrupted"
                      : j.cancelRequested && j.state === "running"
                        ? "Cancelling"
                        : j.state}
                  </Badge>
                </td>
                <td>{j.actor}</td>
                <td>{new Date(j.createdAt).toLocaleString()}</td>
                <td>
                  <button onClick={() => setSelected(j.id)}>
                    View execution
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
        {jobs.length === 0 && (
          <Empty title="No executions here yet">
            Compose operations and image pulls appear here as soon as you submit
            them.
          </Empty>
        )}
      </div>
      <div className="table-footer">
        <button
          disabled={!previous.length}
          onClick={() => {
            setCursor(previous[previous.length - 1]);
            setPrevious(previous.slice(0, -1));
          }}
        >
          Newer
        </button>
        <span>Up to 50 executions per page</span>
        <button
          disabled={!next}
          onClick={() => {
            setPrevious([...previous, cursor]);
            setCursor(next);
          }}
        >
          Older
        </button>
      </div>
      {selected && (
        <JobDialog
          id={selected}
          onClose={() => {
            setSelected("");
            void load();
          }}
        />
      )}
    </>
  );
}
