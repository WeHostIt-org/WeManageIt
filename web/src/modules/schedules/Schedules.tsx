import { LoadingPlaceholder } from "../../components/Skeleton";
import { useEffect, useMemo, useState, type FormEvent } from "react";
import { CalendarClock, Plus, Star } from "lucide-react";
import { api, message } from "../../lib/api";
import { fieldFor, useFormErrors } from "../../lib/formErrors";
import { useLive } from "../../lib/live";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  Modal,
  SectionTitle,
} from "../../components/ui";
import { JobDialog } from "../jobs/Executions";
import { hostSummaryOf } from "./hostSummary";
import SchemaForm, {
  type InputSchema,
  type Values,
} from "../actions/SchemaForm";
import { poll } from "../../lib/poll";
import { currentEdition, serves } from "../../lib/edition";
import {
  formatDate,
  formatFields,
  formatTime,
  inWeekOrder,
  shownZone,
} from "../../lib/datetime";
import { HelpTip } from "../../components/HelpTip";

type Named = { id: string; name: string; access?: string };
// A Schedule runs a Procedure, a Flow or an Action; targets name them as
// procedure:<id>, flow:<id> or action:<id>.
type Kind = "procedure" | "flow" | "action";
type Target = { kind: Kind; id: string; name: string };
type Schedule = {
  id: string;
  name: string;
  procedureId: string;
  flowId: string;
  actionId: string;
  kind: "cron" | "once";
  expression: string;
  timezone: string;
  runAt: string | null;
  missedPolicy: string;
  enabled: boolean;
  version: number;
  nextRun: string;
  owner: string;
  args: Values;
  primary: boolean;
  checkActionId: string;
  errorHandlerId: string;
  recoveryHandlerId: string;
  failures: number;
  // nodeId marks a Schedule a Flow's Schedule node owns: it changes only
  // in the Flow.
  nodeId: string;
  endsAt: string | null;
};
type Occurrence = {
  id: number;
  due: string;
  recordedAt: string;
  outcome: string;
  detail: string;
  jobId: string;
  jobState: string;
  jobs: string[] | null;
  runState: string;
  checkJobId: string;
  handlerJobId: string;
};
type TimelineEntry = {
  scheduleId: string;
  name: string;
  target: Kind;
  at: string;
  upcoming: boolean;
  outcome?: string;
  detail?: string;
  jobId?: string;
  jobState?: string;
  runState?: string;
};
function date(value: string, timezone: string) {
  return formatFields(new Date(value), {
    dateStyle: "medium",
    timeStyle: "long",
    timeZone: timezone,
  });
}
const targetOf = (s: Pick<Schedule, "flowId" | "actionId" | "procedureId">) =>
  s.flowId
    ? "flow:" + s.flowId
    : s.actionId
      ? "action:" + s.actionId
      : "procedure:" + s.procedureId;
const payload = (s: Schedule) => ({
  name: s.name,
  procedureId: s.procedureId,
  flowId: s.flowId,
  actionId: s.actionId,
  kind: s.kind,
  expression: s.expression,
  timezone: s.timezone,
  runAt: s.runAt,
  missedPolicy: s.missedPolicy,
  enabled: s.enabled,
  args: s.args,
  primary: s.primary,
  checkActionId: s.checkActionId,
  errorHandlerId: s.errorHandlerId,
  recoveryHandlerId: s.recoveryHandlerId,
  version: s.version,
});

// Frequencies the builder writes as cron.
type Frequency =
  "minutes" | "hourly" | "daily" | "weekly" | "monthly" | "custom";
type Builder = {
  frequency: Frequency;
  every: number;
  minute: number;
  time: string;
  days: number[];
  day: number;
};
const weekdays = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
function toCron(b: Builder): string {
  const [h, m] = b.time.split(":").map((x) => Number(x) || 0);
  switch (b.frequency) {
    case "minutes":
      return `*/${Math.min(59, Math.max(1, b.every))} * * * *`;
    case "hourly":
      return `${b.minute} * * * *`;
    case "daily":
      return `${m} ${h} * * *`;
    case "weekly":
      return `${m} ${h} * * ${(b.days.length ? b.days : [1]).sort().join(",")}`;
    case "monthly":
      return `${m} ${h} ${b.day} * *`;
  }
  return "";
}
// fromCron reads an expression back into the builder, or custom.
function fromCron(expr: string): Builder {
  const base: Builder = {
    frequency: "custom",
    every: 15,
    minute: 0,
    time: "02:00",
    days: [1],
    day: 1,
  };
  const f = expr.trim().split(/\s+/);
  if (f.length !== 5) return base;
  const [mi, ho, dom, mon, dow] = f;
  const num = (s: string) => /^\d+$/.test(s);
  const time = (h: string, m: string) =>
    `${h.padStart(2, "0")}:${m.padStart(2, "0")}`;
  if (
    /^\*\/\d+$/.test(mi) &&
    ho === "*" &&
    dom === "*" &&
    mon === "*" &&
    dow === "*"
  )
    return { ...base, frequency: "minutes", every: Number(mi.slice(2)) };
  if (num(mi) && ho === "*" && dom === "*" && mon === "*" && dow === "*")
    return { ...base, frequency: "hourly", minute: Number(mi) };
  if (num(mi) && num(ho) && mon === "*") {
    if (dom === "*" && dow === "*")
      return { ...base, frequency: "daily", time: time(ho, mi) };
    if (dom === "*" && /^\d(,\d)*$/.test(dow))
      return {
        ...base,
        frequency: "weekly",
        time: time(ho, mi),
        days: dow.split(",").map(Number),
      };
    if (num(dom) && dow === "*")
      return {
        ...base,
        frequency: "monthly",
        time: time(ho, mi),
        day: Number(dom),
      };
  }
  return base;
}
// localInput formats a time for a datetime-local field.
function localInput(value: Date) {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${value.getFullYear()}-${pad(value.getMonth() + 1)}-${pad(value.getDate())}T${pad(value.getHours())}:${pad(value.getMinutes())}`;
}

// The words that name each Schedule field in an error from Core.
const scheduleTerms = {
  name: "name",
  target: ["procedure", "flow", "action"],
  runAt: ["date and time", "run once"],
  expression: ["cron", "expression", "cron fields"],
  timezone: ["timezone", "time zone", "IANA"],
  missedPolicy: ["missed-run policy", "missed run"],
};
export function Editor({
  schedule,
  targets,
  actions,
  initialTarget,
  close,
  saved,
}: {
  schedule: Schedule | null;
  targets: Target[];
  actions: Named[];
  initialTarget?: string;
  close: () => void;
  saved: () => Promise<void> | void;
}) {
  const [name, setName] = useState(schedule?.name || "");
  const [target, setTarget] = useState(
    schedule
      ? targetOf(schedule)
      : (initialTarget ??
          (targets[0] ? targets[0].kind + ":" + targets[0].id : "")),
  );
  const [kind, setKind] = useState<"cron" | "once">(schedule?.kind ?? "cron");
  const [expression, setExpression] = useState(
    schedule?.expression || "0 2 * * *",
  );
  const [builder, setBuilder] = useState<Builder>(() =>
    fromCron(schedule?.expression || "0 2 * * *"),
  );
  const [runAt, setRunAt] = useState(
    localInput(
      schedule?.runAt
        ? new Date(schedule.runAt)
        : new Date(Date.now() + 3600_000),
    ),
  );
  const [timezone, setTimezone] = useState(
    schedule?.timezone || shownZone() || "UTC",
  );
  const [missedPolicy, setMissedPolicy] = useState(
    schedule?.missedPolicy || "skip",
  );
  const [enabled, setEnabled] = useState(schedule?.enabled ?? true);
  const [primary, setPrimary] = useState(schedule?.primary ?? false);
  const [args, setArgs] = useState<Values>(schedule?.args ?? {});
  const [inputs, setInputs] = useState<InputSchema | null>(null);
  const [check, setCheck] = useState(schedule?.checkActionId ?? "");
  const [onError, setOnError] = useState(schedule?.errorHandlerId ?? "");
  const [onRecover, setOnRecover] = useState(schedule?.recoveryHandlerId ?? "");
  const [preview, setPreview] = useState<string[]>([]),
    [previewError, setPreviewError] = useState("");
  const errs = useFormErrors(scheduleTerms),
    error = errs.error;
  const [busy, setBusy] = useState(false);
  // A preview error about the expression or timezone shows under it.
  const previewField = previewError
    ? fieldFor(previewError, {
        expression: scheduleTerms.expression,
        timezone: scheduleTerms.timezone,
      })
    : undefined;
  const fieldError = (key: string) => {
    const own = errs.field(key);
    return previewField === key && !own.error
      ? { ...own, error: previewError }
      : own;
  };
  const targetKind = target.split(":")[0] as Kind;
  const targetId = target.slice(target.indexOf(":") + 1);
  // A Flow's or Action's inputs, for this Schedule's arguments.
  useEffect(() => {
    let current = true;
    setInputs(null);
    // Actions and Flows only where the edition serves them.
    if (targetKind === "action" && serves(currentEdition(), "actions"))
      api<{ schema?: InputSchema }>("/actions/" + targetId)
        .then((a) => current && setInputs(a.schema ?? {}))
        .catch(() => undefined);
    else if (targetKind === "flow" && serves(currentEdition(), "flows"))
      api<{ definition?: { schema?: InputSchema } }>("/flows/" + targetId)
        .then((f) => current && setInputs(f.definition?.schema ?? {}))
        .catch(() => undefined);
    return () => {
      current = false;
    };
  }, [target]);
  useEffect(() => {
    if (kind === "once") {
      setPreview([new Date(runAt).toISOString()]);
      setPreviewError("");
      return;
    }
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
  }, [expression, timezone, kind, runAt]);
  function build(b: Builder) {
    setBuilder(b);
    if (b.frequency !== "custom") setExpression(toCron(b));
  }
  async function save(event: FormEvent) {
    event.preventDefault();
    setBusy(true);
    errs.clear();
    try {
      await api(
        "/schedules" + (schedule ? "/" + schedule.id : ""),
        schedule ? "PUT" : "POST",
        {
          name,
          procedureId: targetKind === "procedure" ? targetId : "",
          flowId: targetKind === "flow" ? targetId : "",
          actionId: targetKind === "action" ? targetId : "",
          kind,
          expression: kind === "cron" ? expression : "",
          timezone,
          runAt: kind === "once" ? new Date(runAt).toISOString() : null,
          missedPolicy,
          enabled,
          args: targetKind === "procedure" ? {} : args,
          primary: targetKind !== "procedure" && primary,
          checkActionId: targetKind === "procedure" ? "" : check,
          errorHandlerId: onError,
          recoveryHandlerId: onRecover,
          version: schedule?.version || 0,
        },
      );
      await saved();
      close();
    } catch (e) {
      errs.fail(e);
    } finally {
      setBusy(false);
    }
  }
  const actionSelect = (
    label: string,
    value: string,
    set: (v: string) => void,
    hint: string,
  ) => (
    <Field helpDoc="schedules" label={label} hint={hint}>
      <select value={value} onChange={(e) => set(e.target.value)}>
        <option value="">None</option>
        {actions.map((a) => (
          <option key={a.id} value={a.id}>
            {a.name}
          </option>
        ))}
      </select>
    </Field>
  );
  return (
    <Modal
      title={schedule ? "Edit Schedule" : "New Schedule"}
      onClose={close}
      wide
    >
      <form ref={errs.formRef} onSubmit={save} className="schedule-editor">
        <ErrorBox error={error} stay />
        <Field label="Schedule name" {...errs.field("name")}>
          <input
            required
            maxLength={80}
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="Nightly production refresh"
          />
        </Field>
        <Field
          helpDoc="schedules"
          label="Runs"
          {...errs.field("target")}
          hint="Each run uses the current saved Procedure or Flow, or the deployed Action, with this Schedule's arguments."
        >
          <select
            required
            value={target}
            onChange={(e) => setTarget(e.target.value)}
          >
            {(["procedure", "flow", "action"] as const).map((k) =>
              targets.some((t) => t.kind === k) ? (
                <optgroup
                  key={k}
                  label={
                    k === "flow"
                      ? "Flows"
                      : k === "action"
                        ? "Actions"
                        : "Procedures"
                  }
                >
                  {targets
                    .filter((t) => t.kind === k)
                    .map((t) => (
                      <option key={t.id} value={k + ":" + t.id}>
                        {t.name}
                      </option>
                    ))}
                </optgroup>
              ) : null,
            )}
          </select>
        </Field>
        <div className="segmented" role="group" aria-label="When">
          <button
            type="button"
            aria-pressed={kind === "cron"}
            onClick={() => setKind("cron")}
          >
            Repeating
          </button>
          <button
            type="button"
            aria-pressed={kind === "once"}
            onClick={() => setKind("once")}
          >
            Once
          </button>
        </div>
        {kind === "once" ? (
          <Field
            label="Run at"
            hint="Your browser's local time."
            {...errs.field("runAt")}
          >
            <input
              type="datetime-local"
              required
              value={runAt}
              onChange={(e) => setRunAt(e.target.value)}
            />
          </Field>
        ) : (
          <>
            <fieldset className="schedule-builder" aria-label="Repeat">
              <Field label="Frequency">
                <select
                  value={builder.frequency}
                  onChange={(e) =>
                    build({
                      ...builder,
                      frequency: e.target.value as Frequency,
                    })
                  }
                >
                  <option value="minutes">Every few minutes</option>
                  <option value="hourly">Every hour</option>
                  <option value="daily">Every day</option>
                  <option value="weekly">Every week</option>
                  <option value="monthly">Every month</option>
                  <option value="custom">Custom cron</option>
                </select>
              </Field>
              {builder.frequency === "minutes" && (
                <Field label="Every (minutes)">
                  <input
                    type="number"
                    min={1}
                    max={59}
                    value={builder.every}
                    onChange={(e) =>
                      build({ ...builder, every: Number(e.target.value) })
                    }
                  />
                </Field>
              )}
              {builder.frequency === "hourly" && (
                <Field label="At minute">
                  <input
                    type="number"
                    min={0}
                    max={59}
                    value={builder.minute}
                    onChange={(e) =>
                      build({ ...builder, minute: Number(e.target.value) })
                    }
                  />
                </Field>
              )}
              {["daily", "weekly", "monthly"].includes(builder.frequency) && (
                <Field label="At time">
                  <input
                    type="time"
                    value={builder.time}
                    onChange={(e) =>
                      build({ ...builder, time: e.target.value })
                    }
                  />
                </Field>
              )}
              {builder.frequency === "monthly" && (
                <Field label="On day">
                  <input
                    type="number"
                    min={1}
                    max={31}
                    value={builder.day}
                    onChange={(e) =>
                      build({ ...builder, day: Number(e.target.value) })
                    }
                  />
                </Field>
              )}
              {builder.frequency === "weekly" && (
                <div className="weekday-picker" role="group" aria-label="Days">
                  {inWeekOrder(weekdays).map(([d, i]) => (
                    <button
                      key={d}
                      type="button"
                      aria-pressed={builder.days.includes(i)}
                      onClick={() =>
                        build({
                          ...builder,
                          days: builder.days.includes(i)
                            ? builder.days.filter((x) => x !== i)
                            : [...builder.days, i],
                        })
                      }
                    >
                      {d}
                    </button>
                  ))}
                </div>
              )}
            </fieldset>
            <Field
              label="Cron expression"
              keepHint
              {...fieldError("expression")}
              hint="Minute · hour · day of month · month · day of week. Example: 0 2 * * * runs daily at 02:00."
            >
              <input
                required
                maxLength={128}
                value={expression}
                onChange={(e) => {
                  setExpression(e.target.value);
                  setBuilder(fromCron(e.target.value));
                }}
                spellCheck={false}
              />
            </Field>
          </>
        )}
        <Field
          helpDoc="schedules"
          label="Timezone"
          {...fieldError("timezone")}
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
          <h3>{kind === "once" ? "Runs Once" : "Next Five Occurrences"}</h3>
          {!previewField && <ErrorBox error={previewError} />}
          {preview.length ? (
            <ol>
              {preview.map((value) => (
                <li key={value}>{date(value, timezone)}</li>
              ))}
            </ol>
          ) : (
            !previewError && <p>Checking schedule…</p>
          )}
          {kind === "cron" && (
            <small>
              Local times skipped by daylight saving do not run. Repeated local
              times can run twice.
            </small>
          )}
        </section>
        {targetKind !== "procedure" && (
          <section className="schedule-args" aria-label="Arguments">
            <h3>Arguments</h3>
            {inputs === null ? (
              <LoadingPlaceholder label="Reading the inputs…" kind="dialog" />
            ) : (
              <SchemaForm schema={inputs} value={args} onChange={setArgs} />
            )}
            <label className="check">
              <input
                type="checkbox"
                checked={primary}
                onChange={(e) => setPrimary(e.target.checked)}
              />{" "}
              Primary Schedule of this{" "}
              {targetKind === "flow" ? "Flow" : "Action"}
            </label>
          </section>
        )}
        <Field
          label="After downtime or queue pause"
          {...errs.field("missedPolicy")}
        >
          <select
            value={missedPolicy}
            onChange={(e) => setMissedPolicy(e.target.value)}
          >
            <option value="skip">Skip missed runs</option>
            <option value="once">Run once to catch up</option>
          </select>
        </Field>
        <HelpTip doc="schedules" className="muted">
          Runs less than one minute late are accepted. Catch-up combines missed
          runs into one. An active run causes the overlapping run to be skipped.
        </HelpTip>
        <details
          className="schedule-advanced"
          open={Boolean(check || onError || onRecover)}
        >
          <summary>Checks and Handlers</summary>
          {targetKind !== "procedure" &&
            actionSelect(
              "Check before running",
              check,
              setCheck,
              "An Action that receives state, scheduledFor and schedule. false skips the run; a list starts one run per item.",
            )}
          {actionSelect(
            "On failure",
            onError,
            setOnError,
            "Receives error, failures, schedule, scheduledFor and jobs after a failed occurrence.",
          )}
          {actionSelect(
            "On recovery",
            onRecover,
            setOnRecover,
            "Receives failures, schedule and scheduledFor after the first success that follows failures.",
          )}
        </details>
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
            {busy ? "Saving…" : "Save Schedule"}
          </button>
        </div>
      </form>
    </Modal>
  );
}

const outcomeTone = (o: Pick<Occurrence, "outcome" | "runState">) =>
  o.runState === "failed" || o.outcome === "failed" || o.outcome === "blocked"
    ? "bad"
    : o.runState === "succeeded" || o.outcome === "queued"
      ? "good"
      : o.outcome === "checking"
        ? "warn"
        : "neutral";

// History lists a Schedule's occurrences with their runs, checks and
// handlers.
function History({
  schedule,
  onClose,
}: {
  schedule: Schedule;
  onClose: () => void;
}) {
  const [history, setHistory] = useState<Occurrence[]>([]),
    [ready, setReady] = useState(false),
    [error, setError] = useState(""),
    [job, setJob] = useState("");
  useEffect(() => {
    let current = true;
    const refresh = () => {
      api<Occurrence[]>(`/schedules/${schedule.id}/history`)
        .then((h) => {
          if (current) {
            setHistory(h);
            setError("");
            setReady(true);
          }
        })
        .catch((e) => {
          if (current) setError(message(e));
        });
    };
    refresh();
    const stopTimer = poll(refresh, 5000);
    return () => {
      current = false;
      stopTimer();
    };
  }, [schedule.id]);
  if (job) return <JobDialog id={job} onClose={() => setJob("")} />;
  return (
    <Modal wide title={`${schedule.name} · History`} onClose={onClose}>
      <ErrorBox error={error} />
      <p>Latest 100 occurrences. Times shown in {schedule.timezone}.</p>
      {!history.length ? (
        ready && <p>No occurrences recorded yet.</p>
      ) : (
        <div className="schedule-history">
          {history.map((o) => (
            <article key={o.id}>
              <div>
                <strong>{date(o.due, schedule.timezone)}</strong>
                <p>{o.detail}</p>
              </div>
              <Badge tone={outcomeTone(o)}>
                {o.runState || o.jobState || o.outcome}
              </Badge>
              <div className="form-actions">
                {o.checkJobId && (
                  <button
                    className="button"
                    onClick={() => setJob(o.checkJobId)}
                  >
                    View Check
                  </button>
                )}
                {(o.jobs?.length ? o.jobs : o.jobId ? [o.jobId] : []).map(
                  (j, i, all) => (
                    <button
                      key={j}
                      className="button"
                      onClick={() => setJob(j)}
                    >
                      View Execution{all.length > 1 ? ` ${i + 1}` : ""}
                    </button>
                  ),
                )}
                {o.handlerJobId && (
                  <button
                    className="button"
                    onClick={() => setJob(o.handlerJobId)}
                  >
                    View Handler
                  </button>
                )}
              </div>
            </article>
          ))}
        </div>
      )}
    </Modal>
  );
}

// Timeline lists past and upcoming occurrences of every Schedule together,
// by day.
export function Timeline({ workspace }: { workspace?: string }) {
  const [hours, setHours] = useState(24),
    [entries, setEntries] = useState<TimelineEntry[]>([]),
    [error, setError] = useState("");
  useEffect(() => {
    let current = true;
    const refresh = () =>
      api<TimelineEntry[]>(
        `/schedules/timeline?hours=${hours}` +
          (workspace ? "&workspace=" + workspace : ""),
      )
        .then((e) => current && (setEntries(e), setError("")))
        .catch((e) => current && setError(message(e)));
    void refresh();
    const stopTimer = poll(refresh, 15000);
    return () => {
      current = false;
      stopTimer();
    };
  }, [hours, workspace]);
  const days = useMemo(() => {
    const out: [string, TimelineEntry[]][] = [];
    for (const e of entries) {
      const day = formatDate(e.at, {
        weekday: "long",
        month: "long",
        day: "numeric",
      });
      if (!out.length || out[out.length - 1][0] !== day) out.push([day, []]);
      out[out.length - 1][1].push(e);
    }
    return out;
  }, [entries]);
  // Now sits before the first upcoming run.
  const next = entries.find((e) => e.upcoming);
  return (
    <section className="schedule-timeline" aria-label="Timeline">
      <ErrorBox error={error} />
      <Field label="Hours before and after now">
        <select
          value={hours}
          onChange={(e) => setHours(Number(e.target.value))}
        >
          <option value={24}>24 hours</option>
          <option value={72}>3 days</option>
          <option value={168}>7 days</option>
        </select>
      </Field>
      <p className="muted">Times shown in {shownZone()}.</p>
      {!entries.length ? (
        <p className="muted">Nothing ran or is due in this window.</p>
      ) : (
        days.map(([day, list]) => (
          <div key={day} className="timeline-day">
            <h3>{day}</h3>
            <ol>
              {list.map((e, i) => {
                const firstFuture = e === next;
                return (
                  <li
                    key={e.scheduleId + e.at + i}
                    className={e.upcoming ? "upcoming" : "past"}
                  >
                    {firstFuture && <span className="timeline-now">Now</span>}
                    <time dateTime={e.at}>
                      {formatTime(e.at, {
                        hour: "2-digit",
                        minute: "2-digit",
                      })}
                    </time>
                    <strong>{e.name}</strong>
                    <small>{e.target}</small>
                    {!e.upcoming && hostSummaryOf(e.detail) && (
                      <small>{hostSummaryOf(e.detail)}</small>
                    )}
                    {e.upcoming ? (
                      <Badge>upcoming</Badge>
                    ) : (
                      <Badge
                        tone={outcomeTone({
                          outcome: e.outcome ?? "",
                          runState: e.runState ?? "",
                        })}
                      >
                        {e.runState || e.jobState || e.outcome}
                      </Badge>
                    )}
                  </li>
                );
              })}
            </ol>
          </div>
        ))
      )}
    </section>
  );
}

function Card({
  s,
  label,
  busy,
  canEdit,
  onHistory,
  onEdit,
  onToggle,
  onDelete,
}: {
  s: Schedule;
  label: string;
  busy: boolean;
  canEdit: boolean;
  onHistory: () => void;
  onEdit: () => void;
  onToggle: () => void;
  onDelete: () => void;
}) {
  const ended =
    !s.enabled && !!s.endsAt && new Date(s.endsAt).getTime() < Date.now();
  return (
    <article className="panel procedure-card">
      <div className="procedure-card-heading">
        <div>
          <h2>
            <CalendarClock size={20} /> {s.name}
            {s.primary && (
              <span className="primary-mark" title="Primary Schedule">
                <Star size={15} aria-label="Primary Schedule" />
              </span>
            )}
          </h2>
          <p>
            {s.nodeId
              ? `Flow ${label} · Owned by the Flow · Runs as ${s.owner}`
              : `${label} · Owned by ${s.owner}`}
          </p>
        </div>
        {s.nodeId && <Badge tone="flow-trigger">Flow Trigger</Badge>}
        <Badge tone={s.enabled ? "good" : "neutral"}>
          {s.enabled
            ? "Enabled"
            : ended
              ? "Ended"
              : s.kind === "once"
                ? "Done or disabled"
                : "Disabled"}
        </Badge>
        {s.failures > 0 && (
          <Badge tone="bad">{s.failures} failed in a row</Badge>
        )}
      </div>
      <div className="schedule-summary">
        <div>
          <small>{s.kind === "once" ? "ONCE" : "CRON / TIMEZONE"}</small>
          <p>
            {s.kind === "once" ? (
              date(s.runAt ?? s.nextRun, s.timezone)
            ) : (
              <>
                <code>{s.expression}</code> · {s.timezone}
              </>
            )}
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
        {s.nodeId ? (
          <div>
            <small>ENDS</small>
            <p>{s.endsAt ? date(s.endsAt, s.timezone) : "No end date"}</p>
          </div>
        ) : (
          <div>
            <small>MISSED RUNS</small>
            <p>
              {s.missedPolicy === "once" ? "Catch up once" : "Skip"} · Skip
              overlaps
              {s.checkActionId ? " · Checked first" : ""}
            </p>
          </div>
        )}
      </div>
      <div className="form-actions">
        <button className="button" onClick={onHistory}>
          History
        </button>
        {s.nodeId ? (
          <a
            className="button"
            href={"#Flows?flow=" + encodeURIComponent(s.flowId)}
          >
            Open in Flow
          </a>
        ) : (
          canEdit && (
            <>
              <button className="button" onClick={onEdit}>
                Edit
              </button>
              <button className="button" disabled={busy} onClick={onToggle}>
                {s.enabled ? "Disable" : "Enable"}
              </button>
              <button className="button danger" onClick={onDelete}>
                Delete
              </button>
            </>
          )
        )}
      </div>
    </article>
  );
}

// useSchedules loads Schedules and what they can run, and changes them.
function useSchedules(
  workspace: string | undefined,
  target?: string,
  admin = true,
) {
  const [items, setItems] = useState<Schedule[]>([]),
    [targets, setTargets] = useState<Target[]>([]),
    [actions, setActions] = useState<Named[]>([]),
    [ready, setReady] = useState(false),
    [error, setError] = useState(""),
    [paused, setPaused] = useState(false),
    [busy, setBusy] = useState(false);
  const scope = workspace ? "?workspace=" + workspace : "";
  async function load() {
    // Workspace members may not list Procedures, Actions or the queue's
    // settings; they schedule the Flows they can edit.
    const none = () => [] as Named[];
    const [s, p, f, a, config] = await Promise.all([
      api<Schedule[]>("/schedules" + (target ? "?target=" + target : scope)),
      admin ? api<Named[]>("/procedures" + scope) : Promise.resolve(none()),
      // Flows and Actions only where the edition serves them.
      serves(currentEdition(), "flows")
        ? api<Named[]>("/flows" + scope).catch(none)
        : none(),
      serves(currentEdition(), "actions")
        ? api<Named[]>("/actions" + scope).catch(none)
        : none(),
      api<{ paused: boolean }>("/jobs/settings").catch(() => ({
        paused: false,
      })),
    ]);
    setItems(s);
    setActions(a);
    setTargets([
      ...p.map((x) => ({ kind: "procedure" as const, id: x.id, name: x.name })),
      ...f
        .filter((x) => admin || x.access === "write")
        .map((x) => ({ kind: "flow" as const, id: x.id, name: x.name })),
      ...(admin ? a : []).map((x) => ({
        kind: "action" as const,
        id: x.id,
        name: x.name,
      })),
    ]);
    setPaused(config.paused);
    setReady(true);
  }
  useEffect(() => {
    const refresh = () => {
      void load().catch((e) => setError(message(e)));
    };
    refresh();
    return poll(refresh, 15000);
  }, [workspace, target]);
  // Saving a Flow changes its Schedule nodes' Schedules.
  useLive(["api:/schedules*", "api:/flows*"], () =>
    load().catch((e) => setError(message(e))),
  );
  async function change(work: () => Promise<unknown>) {
    setBusy(true);
    setError("");
    try {
      await work();
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const label = (s: Schedule) =>
    targets.find((t) => t.id === (s.flowId || s.actionId || s.procedureId))
      ?.name || (s.flowId ? "Flow" : s.actionId ? "Action" : "Procedure");
  return {
    items,
    targets,
    actions,
    ready,
    error,
    paused,
    busy,
    load,
    change,
    label,
  };
}

function Remove({
  schedule,
  busy,
  onCancel,
  onConfirm,
}: {
  schedule: Schedule;
  busy: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <Modal title="Delete Schedule?" onClose={onCancel}>
      <p>
        Move {schedule.name} to its workspace's trash? Its occurrence history is
        deleted; an administrator can restore the Schedule itself, disabled.
        Existing executions remain available in Executions and will continue.
      </p>
      <div className="form-actions">
        <button className="button" onClick={onCancel}>
          Cancel
        </button>
        <button className="button danger" disabled={busy} onClick={onConfirm}>
          Delete Schedule
        </button>
      </div>
    </Modal>
  );
}

// ItemSchedules shows a Flow's or Action's Schedules, its primary one
// first, on that item's page.
export function ItemSchedules({
  workspace,
  target,
  canEdit = true,
}: {
  workspace?: string;
  target: string;
  canEdit?: boolean;
}) {
  const s = useSchedules(workspace, target);
  const [editing, setEditing] = useState<Schedule | null | undefined>(
      undefined,
    ),
    [removing, setRemoving] = useState<Schedule | null>(null),
    [selected, setSelected] = useState<Schedule | null>(null);
  return (
    <section className="actions-runs item-schedules" aria-label="Schedules">
      <div className="panel-heading">
        <h3>Schedules</h3>
        {canEdit && (
          <button type="button" onClick={() => setEditing(null)}>
            <Plus size={16} /> Add Schedule
          </button>
        )}
      </div>
      <ErrorBox error={s.error} />
      {s.ready && !s.items.length ? (
        <p className="muted">No Schedule runs this yet.</p>
      ) : (
        <ul className="item-schedule-list">
          {s.items.map((x) => (
            <li key={x.id}>
              {x.primary && <Badge tone="good">primary</Badge>}
              <strong>{x.name}</strong>
              <span className="muted">
                {x.kind === "once" ? (
                  "once " + date(x.runAt ?? x.nextRun, x.timezone)
                ) : (
                  <>
                    <code>{x.expression}</code> ({x.timezone})
                  </>
                )}{" "}
                ·{" "}
                {x.enabled ? "next " + date(x.nextRun, x.timezone) : "disabled"}
              </span>
              <button type="button" onClick={() => setSelected(x)}>
                History
              </button>
              {x.nodeId ? (
                <Badge tone="flow-trigger">Flow Trigger</Badge>
              ) : (
                canEdit && (
                  <>
                    <button type="button" onClick={() => setEditing(x)}>
                      Edit
                    </button>
                    <button type="button" onClick={() => setRemoving(x)}>
                      Delete
                    </button>
                  </>
                )
              )}
            </li>
          ))}
        </ul>
      )}
      {editing !== undefined && (
        <Editor
          schedule={editing}
          targets={s.targets}
          actions={s.actions}
          initialTarget={target}
          close={() => setEditing(undefined)}
          saved={s.load}
        />
      )}
      {selected && (
        <History schedule={selected} onClose={() => setSelected(null)} />
      )}
      {removing && (
        <Remove
          schedule={removing}
          busy={s.busy}
          onCancel={() => setRemoving(null)}
          onConfirm={() =>
            void s
              .change(() =>
                api(`/schedules/${removing.id}`, "DELETE", {
                  version: removing.version,
                }),
              )
              .then(() => setRemoving(null))
          }
        />
      )}
    </section>
  );
}

// workspace limits the list, and what a Schedule can run, to an
// automation workspace; a Schedule lives in its target's workspace.
// admin is an instance administrator; canEdit lets workspace Developers
// and admins schedule the Flows they can edit. Others read.
export default function Schedules({
  workspace,
  admin = true,
  canEdit = true,
}: {
  workspace?: string;
  admin?: boolean;
  canEdit?: boolean;
}) {
  const s = useSchedules(workspace, undefined, admin);
  const [view, setView] = useState<"list" | "timeline">("list");
  const [editing, setEditing] = useState<Schedule | null | undefined>(
    undefined,
  );
  const [removing, setRemoving] = useState<Schedule | null>(null);
  const [selected, setSelected] = useState<Schedule | null>(null);
  return (
    <>
      <SectionTitle
        helpDoc="schedules"
        eyebrow="AUTOMATION"
        title="Schedules"
        description="Run your Procedures, Flows and Actions on a timetable or once, with checks and failure handlers."
        action={
          canEdit && (
            <button
              className="button primary"
              disabled={!s.targets.length}
              onClick={() => setEditing(null)}
            >
              <Plus size={16} /> New Schedule
            </button>
          )
        }
      />
      <ErrorBox error={s.error} />
      {s.paused && (
        <div className="notice">
          The execution queue is paused. Schedules will apply their missed-run
          policy when it resumes.
        </div>
      )}
      <div className="segmented" role="group" aria-label="Schedules view">
        <button
          type="button"
          aria-pressed={view === "list"}
          onClick={() => setView("list")}
        >
          Schedules
        </button>
        <button
          type="button"
          aria-pressed={view === "timeline"}
          onClick={() => setView("timeline")}
        >
          Timeline
        </button>
      </div>
      {view === "timeline" ? (
        <Timeline workspace={workspace} />
      ) : !s.ready ? (
        <LoadingPlaceholder label="Loading Schedules…" />
      ) : !s.items.length ? (
        <Empty
          title={
            s.targets.length
              ? "Give Your Workflows a Timetable"
              : "Create a Procedure, Flow or Action First"
          }
          action={
            canEdit && s.targets.length ? (
              <button type="button" onClick={() => setEditing(null)}>
                New Schedule
              </button>
            ) : undefined
          }
        >
          {s.targets.length
            ? "No Schedules yet."
            : "There is nothing to schedule yet."}
        </Empty>
      ) : (
        <div className="procedure-list">
          {s.items.map((x) => (
            <Card
              key={x.id}
              s={x}
              label={s.label(x)}
              busy={s.busy}
              canEdit={canEdit}
              onHistory={() => setSelected(x)}
              onEdit={() => setEditing(x)}
              onToggle={() =>
                void s.change(() =>
                  api(`/schedules/${x.id}`, "PUT", {
                    ...payload(x),
                    enabled: !x.enabled,
                  }),
                )
              }
              onDelete={() => setRemoving(x)}
            />
          ))}
        </div>
      )}
      {editing !== undefined && (
        <Editor
          schedule={editing}
          targets={s.targets}
          actions={s.actions}
          close={() => setEditing(undefined)}
          saved={s.load}
        />
      )}
      {selected && (
        <History schedule={selected} onClose={() => setSelected(null)} />
      )}
      {removing && (
        <Remove
          schedule={removing}
          busy={s.busy}
          onCancel={() => setRemoving(null)}
          onConfirm={() =>
            void s
              .change(() =>
                api(`/schedules/${removing.id}`, "DELETE", {
                  version: removing.version,
                }),
              )
              .then(() => setRemoving(null))
          }
        />
      )}
    </>
  );
}
