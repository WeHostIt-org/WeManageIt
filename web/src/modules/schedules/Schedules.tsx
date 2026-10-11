import { useEffect, useState, type FormEvent } from "react";
import { CalendarClock, Plus } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { JobDialog } from "../jobs/Executions";

type Procedure = { id: string; name: string };
// A Schedule runs a Procedure or a Flow; targets name them as
// procedure:<id> or flow:<id>.
type Target = { kind: "procedure" | "flow"; id: string; name: string };
type Schedule = {
  id: string;
  name: string;
  procedureId: string;
  flowId: string;
  expression: string;
  timezone: string;
  missedPolicy: string;
  enabled: boolean;
  version: number;
  nextRun: string;
  owner: string;
};
type Occurrence = {
  id: number;
  due: string;
  recordedAt: string;
  outcome: string;
  detail: string;
  jobId: string;
  jobState: string;
};
function date(value: string, timezone: string) {
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "long",
    timeZone: timezone,
  }).format(new Date(value));
}
const payload = (s: Schedule) => ({
  name: s.name,
  procedureId: s.procedureId,
  flowId: s.flowId,
  expression: s.expression,
  timezone: s.timezone,
  missedPolicy: s.missedPolicy,
  enabled: s.enabled,
  version: s.version,
});
function Editor({
  schedule,
  targets,
  close,
  saved,
}: {
  schedule: Schedule | null;
  targets: Target[];
  close: () => void;
  saved: () => Promise<void>;
}) {
  const [name, setName] = useState(schedule?.name || "");
  const [target, setTarget] = useState(
    schedule
      ? schedule.flowId
        ? "flow:" + schedule.flowId
        : "procedure:" + schedule.procedureId
      : targets[0]
        ? targets[0].kind + ":" + targets[0].id
        : "",
  );
  const [expression, setExpression] = useState(
    schedule?.expression || "0 2 * * *",
  );
  const [timezone, setTimezone] = useState(
    schedule?.timezone ||
      Intl.DateTimeFormat().resolvedOptions().timeZone ||
      "UTC",
  );
  const [missedPolicy, setMissedPolicy] = useState(
    schedule?.missedPolicy || "skip",
  );
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true);
  const [preview, setPreview] = useState<string[]>([]),
    [previewError, setPreviewError] = useState("");
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  useEffect(() => {
    let current = true;
    setPreview([]);
    setPreviewError("");
    const timer = setTimeout(() => {
      api<string[]>("/schedules/preview", "POST", { expression, timezone })
        .then((result) => {
          if (current) setPreview(result);
        })
        .catch((e) => {
          if (current) setPreviewError(message(e));
        });
    }, 250);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [expression, timezone]);
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api(
        "/schedules" + (schedule ? "/" + schedule.id : ""),
        schedule ? "PUT" : "POST",
        {
          name,
          procedureId: target.startsWith("procedure:") ? target.slice(10) : "",
          flowId: target.startsWith("flow:") ? target.slice(5) : "",
          expression,
          timezone,
          missedPolicy,
          enabled,
          version: schedule?.version || 0,
        },
      );
      await saved();
      close();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal title={schedule ? "Edit schedule" : "New schedule"} onClose={close}>
      <form onSubmit={save}>
        <ErrorBox error={error} />
        <Field label="Schedule name">
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Nightly production refresh"
          />
        </Field>
        <Field
          label="Runs"
          hint="Each run uses the current saved Procedure or Flow. A Flow runs with its default inputs."
        >
          <select
            required
            value={target}
            onChange={(e) => setTarget(e.target.value)}
          >
            {(["procedure", "flow"] as const).map((kind) =>
              targets.some((t) => t.kind === kind) ? (
                <optgroup
                  key={kind}
                  label={kind === "flow" ? "Flows" : "Procedures"}
                >
                  {targets
                    .filter((t) => t.kind === kind)
                    .map((t) => (
                      <option key={t.id} value={kind + ":" + t.id}>
                        {t.name}
                      </option>
                    ))}
                </optgroup>
              ) : null,
            )}
          </select>
        </Field>
        <Field
          label="Cron expression"
          hint="Minute · hour · day of month · month · day of week. Example: 0 2 * * * runs daily at 02:00."
        >
          <input
            required
            maxLength={128}
            value={expression}
            onChange={(e) => setExpression(e.target.value)}
            spellCheck={false}
          />
        </Field>
        <Field
          label="Timezone"
          hint="IANA name, such as America/Toronto, Europe/London or UTC."
        >
          <input
            required
            maxLength={100}
            value={timezone}
            onChange={(e) => setTimezone(e.target.value)}
            spellCheck={false}
          />
        </Field>
        <section className="schedule-preview" aria-live="polite">
          <h3>Next five occurrences</h3>
          <ErrorBox error={previewError} />
          {preview.length ? (
            <ol>
              {preview.map((value) => (
                <li key={value}>{date(value, timezone)}</li>
              ))}
            </ol>
          ) : (
            !previewError && <p>Checking schedule…</p>
          )}
          <small>
            Local times skipped by daylight saving do not run. Repeated local
            times can run twice.
          </small>
        </section>
        <Field label="After downtime or queue pause">
          <select
            value={missedPolicy}
            onChange={(e) => setMissedPolicy(e.target.value)}
          >
            <option value="skip">Skip missed runs</option>
            <option value="once">Run once to catch up</option>
          </select>
        </Field>
        <p className="muted">
          Runs less than one minute late are accepted. Catch-up combines missed
          runs into one. An active procedure causes the overlapping run to be
          skipped.
        </p>
        <Field label="Schedule status">
          <select
            value={enabled ? "enabled" : "disabled"}
            onChange={(e) => setEnabled(e.target.value === "enabled")}
          >
            <option value="enabled">Enabled</option>
            <option value="disabled">Disabled</option>
          </select>
        </Field>
        <p className="muted">
          Saving starts a fresh schedule from now and makes you its execution
          owner. Already queued jobs continue.
        </p>
        <div className="form-actions">
          <button type="button" className="button" onClick={close}>
            Cancel
          </button>
          <button className="button primary" disabled={busy || !preview.length}>
            {busy ? "Saving…" : "Save schedule"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
// workspace limits the list, and the Procedures and Flows a Schedule can
// run, to an automation workspace; a Schedule lives in their workspace.
export default function Schedules({ workspace }: { workspace?: string }) {
  const [items, setItems] = useState<Schedule[]>([]),
    [targets, setTargets] = useState<Target[]>([]);
  const [ready, setReady] = useState(false),
    [error, setError] = useState("");
  const [editing, setEditing] = useState<Schedule | null | undefined>(
    undefined,
  );
  const [removing, setRemoving] = useState<Schedule | null>(null),
    [busy, setBusy] = useState(false);
  const [selected, setSelected] = useState<Schedule | null>(null),
    [history, setHistory] = useState<Occurrence[]>([]),
    [historyError, setHistoryError] = useState("");
  const [job, setJob] = useState(""),
    [paused, setPaused] = useState(false);
  async function load() {
    const [s, p, f, config] = await Promise.all([
      api<Schedule[]>(
        "/schedules" + (workspace ? "?workspace=" + workspace : ""),
      ),
      api<Procedure[]>(
        "/procedures" + (workspace ? "?workspace=" + workspace : ""),
      ),
      api<Procedure[]>("/flows" + (workspace ? "?workspace=" + workspace : "")),
      api<{ paused: boolean }>("/jobs/settings"),
    ]);
    setItems(s);
    setTargets([
      ...p.map((x) => ({ kind: "procedure" as const, id: x.id, name: x.name })),
      ...f.map((x) => ({ kind: "flow" as const, id: x.id, name: x.name })),
    ]);
    setPaused(config.paused);
    setReady(true);
  }
  useEffect(() => {
    const refresh = () => {
      void load().catch((e) => setError(message(e)));
    };
    refresh();
    const timer = setInterval(refresh, 15000);
    return () => clearInterval(timer);
  }, [workspace]);
  useEffect(() => {
    if (!selected) return;
    let current = true;
    setHistory([]);
    setHistoryError("");
    const refresh = () => {
      api<Occurrence[]>(`/schedules/${selected.id}/history`)
        .then((h) => {
          if (current) {
            setHistory(h);
            setHistoryError("");
          }
        })
        .catch((e) => {
          if (current) setHistoryError(message(e));
        });
    };
    refresh();
    const timer = setInterval(refresh, 5000);
    return () => {
      current = false;
      clearInterval(timer);
    };
  }, [selected?.id]);
  async function toggle(s: Schedule) {
    setBusy(true);
    setError("");
    try {
      await api(`/schedules/${s.id}`, "PUT", {
        ...payload(s),
        enabled: !s.enabled,
      });
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  async function remove() {
    if (!removing) return;
    setBusy(true);
    setError("");
    try {
      await api(`/schedules/${removing.id}`, "DELETE", {
        version: removing.version,
      });
      setRemoving(null);
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <>
      <SectionTitle
        eyebrow="AUTOMATION"
        title="Schedules"
        description="Run your Procedures and Flows on a recurring timetable."
        action={
          <button
            className="button primary"
            disabled={!targets.length}
            onClick={() => setEditing(null)}
          >
            <Plus size={16} /> New schedule
          </button>
        }
      />
      <ErrorBox error={error} />
      {paused && (
        <div className="notice">
          The execution queue is paused. Schedules will apply their missed-run
          policy when it resumes.
        </div>
      )}
      {!ready ? (
        <p>Loading schedules…</p>
      ) : !items.length ? (
        <Empty
          title={
            targets.length
              ? "Give your workflows a timetable"
              : "Create a Procedure or Flow first"
          }
        >
          {targets.length
            ? "Schedule a Procedure or Flow, choose its timezone and preview when it will run."
            : "Schedules run saved Procedures and Flows. Add one, then return here."}
        </Empty>
      ) : (
        <div className="procedure-list">
          {items.map((s) => (
            <article className="panel procedure-card" key={s.id}>
              <div className="procedure-card-heading">
                <div>
                  <h2>
                    <CalendarClock size={20} /> {s.name}
                  </h2>
                  <p>
                    {targets.find((t) => t.id === (s.flowId || s.procedureId))
                      ?.name || (s.flowId ? "Flow" : "Procedure")}{" "}
                    · Owned by {s.owner}
                  </p>
                </div>
                <Badge tone={s.enabled ? "good" : "neutral"}>
                  {s.enabled ? "Enabled" : "Disabled"}
                </Badge>
              </div>
              <div className="schedule-summary">
                <div>
                  <small>CRON / TIMEZONE</small>
                  <p>
                    <code>{s.expression}</code> · {s.timezone}
                  </p>
                </div>
                <div>
                  <small>{s.enabled ? "NEXT RUN" : "STATUS"}</small>
                  <p>
                    {s.enabled
                      ? date(s.nextRun, s.timezone)
                      : "Disabled — re-enabling starts from now"}
                  </p>
                </div>
                <div>
                  <small>MISSED RUNS</small>
                  <p>
                    {s.missedPolicy === "once" ? "Catch up once" : "Skip"} ·
                    Skip overlaps
                  </p>
                </div>
              </div>
              <div className="form-actions">
                <button className="button" onClick={() => setSelected(s)}>
                  History
                </button>
                <button className="button" onClick={() => setEditing(s)}>
                  Edit
                </button>
                <button
                  className="button"
                  disabled={busy}
                  onClick={() => void toggle(s)}
                >
                  {s.enabled ? "Disable" : "Enable"}
                </button>
                <button
                  className="button danger"
                  onClick={() => setRemoving(s)}
                >
                  Delete
                </button>
              </div>
            </article>
          ))}
        </div>
      )}
      {editing !== undefined && (
        <Editor
          schedule={editing}
          targets={targets}
          close={() => setEditing(undefined)}
          saved={load}
        />
      )}
      {selected && !job && (
        <Modal
          wide
          title={`${selected.name} · History`}
          onClose={() => setSelected(null)}
        >
          <ErrorBox error={historyError} />
          <p>Latest 100 occurrences. Times shown in {selected.timezone}.</p>
          {!history.length ? (
            <p>No occurrences recorded yet.</p>
          ) : (
            <div className="schedule-history">
              {history.map((o) => (
                <article key={o.id}>
                  <div>
                    <strong>{date(o.due, selected.timezone)}</strong>
                    <p>{o.detail}</p>
                  </div>
                  <Badge
                    tone={
                      o.outcome === "queued"
                        ? "good"
                        : o.outcome === "failed" || o.outcome === "blocked"
                          ? "bad"
                          : "neutral"
                    }
                  >
                    {o.jobState || o.outcome}
                  </Badge>
                  {o.jobId && (
                    <button className="button" onClick={() => setJob(o.jobId)}>
                      View execution
                    </button>
                  )}
                </article>
              ))}
            </div>
          )}
        </Modal>
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
      {removing && (
        <Modal title="Delete schedule?" onClose={() => setRemoving(null)}>
          <p>
            Move {removing.name} to its workspace's trash? Its occurrence
            history is deleted; an administrator can restore the Schedule
            itself, disabled. Existing executions remain available in Executions
            and will continue.
          </p>
          <div className="form-actions">
            <button className="button" onClick={() => setRemoving(null)}>
              Cancel
            </button>
            <button
              className="button danger"
              disabled={busy}
              onClick={() => void remove()}
            >
              Delete schedule
            </button>
          </div>
        </Modal>
      )}
    </>
  );
}
