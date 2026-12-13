import { Button } from "../../components/Button";
import { useEffect, useState } from "react";
import { CalendarClock, Play, Plus, X } from "lucide-react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, ErrorBox, Field, LiveNotice } from "../../components/ui";
import { useLive } from "../../lib/live";
import { isStandalone, serves, useEdition } from "../../lib/edition";
import type { Job } from "../jobs/Executions";
import {
  date,
  short,
  type Person,
  type Plan,
  type PlanItem,
  type Policy,
  type Run,
  type Window,
} from "./shared";
import { HelpTip } from "../../components/HelpTip";
import {
  listedSteps,
  needsYouLine,
  noChangeReasons,
  noFixGroup,
  noFixUnder,
  runLabels,
  runTone,
  stepCounts,
  stepLabels,
  stepTone,
  summaryOf,
  verifiedLine,
  waitingCounts,
  type RunTarget,
} from "./runSummary";

const findingCount = (n: number) => `${n} ${n === 1 ? "finding" : "findings"}`;

// NoFixLine is one image or Server whose findings have no fixed version.
function NoFixLine({ t, under }: { t: RunTarget; under?: boolean }) {
  return (
    <small className="muted">
      {under ? "Also no fix available yet: " : ""}
      {!under && <strong>{t.target}</strong>}
      {!under && t.environment && ` on ${t.environment}`}
      {!under && ": "}
      {findingCount(t.findings)}
    </small>
  );
}

// StepPlaces shows the servers and containers a step was planned and
// approved for: a run changes nothing else.
export function StepPlaces({ item }: { item: PlanItem }) {
  if (!executableActions.includes(item.action)) return null;
  if (!item.places)
    return (
      <p className="muted">
        Planned before plans recorded their Servers: make the plan again to run
        it.
      </p>
    );
  return (
    <p>
      <small>
        Changes only:{" "}
        {item.places.length === 0
          ? "not in use on any Server"
          : item.places
              .map(
                (p) =>
                  p.environment +
                  (p.containers.length ? ` (${p.containers.join(", ")})` : ""),
              )
              .join("; ")}
      </small>
    </p>
  );
}

const executableActions = [
  "upgrade-packages",
  "install-packages",
  "kernel-upgrade",
  "update-image",
  "use-fixed-image",
  "rebuild",
  "rebuild-image",
];

// PlanAmendment sets a plan's override reason and Procedure substitutions.
// They are approved with the plan, so saving returns it to draft.
export function PlanAmendment({
  plan,
  onChanged,
}: {
  plan: Plan;
  onChanged: (p: Plan) => void;
}) {
  const saved = {
      override: plan.override ?? "",
      procedures: Object.entries(plan.procedures ?? {})
        .map(([step, id]) => `${Number(step) + 1}=${id}`)
        .join(", "),
    },
    [override, setOverride] = useState(saved.override),
    [procedures, setProcedures] = useState(saved.procedures),
    [base, setBase] = useState(saved),
    [error, setError] = useState("");
  // Standalone apps (WeSecureIt) fix findings by replacing images and
  // installing host packages only: substitutions a plan of the full
  // WeManageIt has can be cleared there, and none added.
  const edition = useEdition();
  const substitutions = !isStandalone(edition) || saved.procedures !== "";
  // When the plan changes elsewhere, untouched fields follow it; edited
  // ones are kept, with an offer to reload.
  const edited = override !== base.override || procedures !== base.procedures;
  const changed =
    saved.override !== base.override || saved.procedures !== base.procedures;
  useEffect(() => {
    if (changed && !edited) {
      setOverride(saved.override);
      setProcedures(saved.procedures);
      setBase(saved);
    }
  }, [changed, edited]);
  function reload() {
    setOverride(saved.override);
    setProcedures(saved.procedures);
    setBase(saved);
  }
  async function save() {
    const map: Record<string, string> = {};
    for (const part of procedures.split(",")) {
      const [step, id] = part.split("=").map((s) => s.trim());
      if (!step) continue;
      if (!id || !/^\d+$/.test(step) || Number(step) < 1) {
        setError("Write substitutions as step=Procedure ID, such as 2=…");
        return;
      }
      map[String(Number(step) - 1)] = id;
    }
    try {
      const p = await api<Plan>(
        `/vulnerabilities/plans/${plan.id}/amendment`,
        "PUT",
        { override, procedures: map },
      );
      setBase({ override, procedures });
      onChanged(p);
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <details className="plan-amendment">
      <summary>
        {substitutions ? "Override and Procedure Substitutions" : "Override"}
      </summary>
      <p className="muted">
        Saving returns the plan to draft, to be reviewed or approved again
        {plan.amendedBy ? ` (last set by ${plan.amendedBy})` : ""}.
      </p>
      <ErrorBox error={error} />
      <LiveNotice stale={changed && edited} onReload={reload} />
      <Field label="Reason to run outside the maintenance windows">
        <input
          value={override}
          maxLength={500}
          onChange={(e) => setOverride(e.target.value)}
        />
      </Field>
      {substitutions && (
        <Field
          helpDoc="vulnerabilities"
          label="Procedures instead of steps (step=Procedure ID, comma-separated)"
          hint={
            isStandalone(edition)
              ? `Procedure substitutions are not included in ${edition.product}: clear them to run the plan here.`
              : undefined
          }
        >
          <input
            className="mono"
            value={procedures}
            onChange={(e) => setProcedures(e.target.value)}
          />
        </Field>
      )}
      <div className="form-actions">
        <Button busyLabel="Saving…" onClick={() => save()}>
          Save and Ask for Approval Again
        </Button>
      </div>
    </details>
  );
}

// RunsPanel runs a reviewed plan and shows its runs with their evidence.
export function RunsPanel({
  plan,
  admin,
  onJob,
}: {
  plan: Plan;
  admin: boolean;
  onJob: (id: string) => void;
}) {
  const [runs, setRuns] = useState<Run[] | null>(null),
    [notice, setNotice] = useState(""),
    [error, setError] = useState("");
  async function load() {
    try {
      setRuns(await api<Run[]>("/vulnerabilities/runs?plan=" + plan.id));
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [plan.id]);
  // Runs change as they progress, whoever started them; runs publish
  // their plan's path.
  useLive([`api:/vulnerabilities/plans/${plan.id}`], load);
  async function start(when: "now" | "window") {
    setNotice("");
    try {
      // The override is the plan's, approved with it.
      const body = { when };
      if (when === "now") {
        onJob(
          (
            await api<Job>(
              `/vulnerabilities/plans/${plan.id}/runs`,
              "POST",
              body,
            )
          ).id,
        );
      } else {
        const r = await api<{ scheduledFor: string }>(
          `/vulnerabilities/plans/${plan.id}/runs`,
          "POST",
          body,
        );
        setNotice("Scheduled for " + date(r.scheduledFor) + ".");
      }
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    }
  }
  return (
    <section aria-label="Runs">
      <h4>Runs</h4>
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {admin && plan.status === "reviewed" && (
        <div className="form-actions run-actions">
          <small className="muted">
            {plan.override
              ? "May run outside the maintenance windows: " + plan.override
              : "Runs only in the maintenance windows when they are required."}
          </small>
          <Button busyLabel="Running…" onClick={() => start("window")}>
            <CalendarClock size={16} />
            Run in the Next Window
          </Button>
          <Button
            busyLabel="Running…"
            className="primary"
            onClick={() => start("now")}
          >
            <Play size={16} />
            Run Now
          </Button>
        </div>
      )}
      {plan.status !== "reviewed" && (
        <p className="muted">
          Plans run once an administrator has reviewed them.
        </p>
      )}
      {runs?.length === 0 && <p className="muted">Not run yet.</p>}
      {runs?.map((r) => {
        const summary = summaryOf(r),
          why = noChangeReasons(r.status, r.steps),
          needs = needsYouLine(summary),
          waiting = waitingCounts(summary),
          noFix = noFixGroup(summary);
        return (
          <details key={r.id} className="run" open={r === runs[0]}>
            <summary>
              <Badge tone={runTone[r.status] ?? "neutral"}>
                {runLabels[r.status] ?? r.status}
              </Badge>{" "}
              {r.steps.length > 0 && <strong>{verifiedLine(summary)}</strong>}{" "}
              <small className="muted">
                {r.requestedBy},{" "}
                {date(r.startedAt ?? r.scheduledFor ?? r.createdAt)}
              </small>
              {r.override && (
                <small className="muted">
                  {" "}
                  · outside the windows: {r.override}
                </small>
              )}
            </summary>
            {waiting.length > 0 && (
              <ul className="plain-list run-counts" aria-label="Not verified">
                {waiting.map((w) => (
                  <li key={w.label}>
                    <strong>{w.count}</strong> {w.label}
                  </li>
                ))}
              </ul>
            )}
            {why && <p>{why}</p>}
            {needs && (
              <p>
                <Badge tone="warn">Needs You</Badge> {needs}
              </p>
            )}
            <ol className="plain-list" aria-label="Run steps">
              {listedSteps(r.steps).map((s) => (
                <li key={s.index}>
                  <Badge tone={stepTone[s.status] ?? "neutral"}>
                    {stepLabels[s.status] ?? s.status}
                  </Badge>{" "}
                  <strong>{s.target}</strong>{" "}
                  {s.environment && (
                    <small className="muted">on {s.environment}</small>
                  )}
                  <small>{s.detail}</small>
                  {(s.status === "succeeded" ||
                    s.status === "restart-needed") &&
                    s.manual &&
                    s.manual.length > 0 && (
                      <ul
                        className="plain-list step-manual"
                        aria-label="To do by hand"
                      >
                        {s.manual.map((m) => (
                          <li key={m}>
                            <small className="muted">By hand: {m}</small>
                          </li>
                        ))}
                      </ul>
                    )}
                  {s.backup && (
                    <small className="muted">
                      Backup: {s.backup.policy} run {s.backup.runId.slice(0, 8)}{" "}
                      of {date(s.backup.finishedAt)}
                      {s.backup.ran && " (run first)"}
                    </small>
                  )}
                  {s.before.map((b, i) => (
                    <small key={b.name} className="mono muted">
                      {b.name}: {short(b.imageId)} →{" "}
                      {s.after[i] ? short(s.after[i].imageId) : "—"}
                      {s.after[i]?.health && ` (${s.after[i].health})`}
                    </small>
                  ))}
                  {s.workloads && (
                    <small className="muted">{s.workloads}</small>
                  )}
                  {s.rollback.condition && (
                    <small className="muted">
                      Rollback: {s.rollback.condition}
                      {s.rollback.attempted && ` — ${s.rollback.result}`}
                    </small>
                  )}
                  <small>
                    {stepCounts(s).verified} verified, {stepCounts(s).still}{" "}
                    still reported
                  </small>
                  {noFixUnder(summary, s.index) && (
                    <NoFixLine t={noFixUnder(summary, s.index)!} under />
                  )}
                </li>
              ))}
            </ol>
            {noFix.length > 0 && (
              <section className="run-nofix" aria-label="No Fix Available Yet">
                <h4>No Fix Available Yet</h4>
                <p className="help-text">
                  No fixed version is published for these findings, so there was
                  nothing to run. A later scan picks up a fix once one exists.
                </p>
                <ul className="plain-list">
                  {noFix.map((t) => (
                    <li key={t.target}>
                      <NoFixLine t={t} />
                    </li>
                  ))}
                </ul>
              </section>
            )}
          </details>
        );
      })}
    </section>
  );
}

const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

// PolicyMore edits windows, remediation, reports, AI, access and retention.
export function PolicyMore({
  policy,
  setPolicy,
  admin,
  people,
  environments,
}: {
  policy: Policy;
  setPolicy: (p: Policy) => void;
  admin: boolean;
  people: Person[];
  environments: Environment[];
}) {
  const r = policy.remediation;
  const setRemediation = (change: Partial<Policy["remediation"]>) =>
    setPolicy({ ...policy, remediation: { ...r, ...change } });
  // A backup before each step needs backup policies. Where the edition has
  // none (WeSecureIt), one the full WeManageIt set shows, to be turned off.
  const edition = useEdition();
  const withBackups = serves(edition, "backuppolicies");
  const [backupSet] = useState(r.backupMaxAgeHours > 0);
  const backups = withBackups || backupSet;
  const setWindow = (i: number, change: Partial<Window>) =>
    setPolicy({
      ...policy,
      windows: policy.windows.map((w, j) =>
        j === i ? { ...w, ...change } : w,
      ),
    });
  const number = (
    label: string,
    value: number,
    set: (n: number) => void,
    hint?: string,
  ) => (
    <Field helpDoc="vulnerabilities" label={label} hint={hint}>
      <input
        type="number"
        disabled={!admin}
        value={value}
        onChange={(e) => set(Number(e.target.value))}
      />
    </Field>
  );
  const servers = environments.filter((e) => e.kind === "docker");
  return (
    <>
      <h4>Maintenance Windows</h4>
      {policy.windows.map((w, i) => (
        <fieldset
          key={i}
          className="backup-source"
          aria-label={"Window " + (i + 1)}
        >
          <div className="form-grid window-fields">
            <Field label="Window name">
              <input
                disabled={!admin}
                value={w.name}
                onChange={(e) => setWindow(i, { name: e.target.value })}
              />
            </Field>
            <Field label="Window timezone">
              <input
                disabled={!admin}
                value={w.timezone}
                onChange={(e) => setWindow(i, { timezone: e.target.value })}
              />
            </Field>
            <Field label="Starts">
              <input
                type="time"
                disabled={!admin}
                value={w.start}
                onChange={(e) => setWindow(i, { start: e.target.value })}
              />
            </Field>
            <Field label="Ends">
              <input
                type="time"
                disabled={!admin}
                value={w.end}
                onChange={(e) => setWindow(i, { end: e.target.value })}
              />
            </Field>
          </div>
          <div className="automation-days">
            {dayNames.map((d, n) => (
              <label className="check" key={d}>
                <input
                  type="checkbox"
                  disabled={!admin}
                  checked={w.days.includes(n)}
                  onChange={(e) =>
                    setWindow(i, {
                      days: e.target.checked
                        ? [...w.days, n].sort()
                        : w.days.filter((x) => x !== n),
                    })
                  }
                />
                {d}
              </label>
            ))}
            {admin && (
              <button
                type="button"
                onClick={() =>
                  setPolicy({
                    ...policy,
                    windows: policy.windows.filter((_, j) => j !== i),
                  })
                }
              >
                <X size={16} />
                Remove
              </button>
            )}
          </div>
        </fieldset>
      ))}
      {admin && (
        <div>
          <button
            type="button"
            onClick={() =>
              setPolicy({
                ...policy,
                windows: [
                  ...policy.windows,
                  {
                    name: "Nightly",
                    days: [1, 2, 3, 4, 5],
                    start: "02:00",
                    end: "04:00",
                    timezone: "UTC",
                  },
                ],
              })
            }
          >
            <Plus size={16} />
            Add Window
          </button>
        </div>
      )}
      <h4>Remediation Runs</h4>
      <label className="check">
        <input
          type="checkbox"
          disabled={!admin}
          checked={r.requireWindow}
          onChange={(e) => setRemediation({ requireWindow: e.target.checked })}
        />
        Run only in maintenance windows, unless overridden with a reason
      </label>
      <div className="form-grid">
        {backups &&
          number(
            "Backup no older than (hours)",
            r.backupMaxAgeHours,
            (n) => setRemediation({ backupMaxAgeHours: n }),
            withBackups
              ? "0 turns the backup gate off."
              : `Backups are not included in ${edition.product}: set 0 to run fixes here.`,
          )}
        {number(
          "Batch size",
          r.batchSize,
          (n) => setRemediation({ batchSize: n }),
          "After the canary step.",
        )}
        {number("Stop after failed steps", r.failureLimit, (n) =>
          setRemediation({ failureLimit: n }),
        )}
        {number("Health wait (seconds)", r.healthSeconds, (n) =>
          setRemediation({ healthSeconds: n }),
        )}
        {number(
          "Step time (minutes)",
          r.stepMinutes ?? 30,
          (n) => setRemediation({ stepMinutes: n }),
          "How long one change may take, such as a Compose up waiting for health checks, before the step fails and rolls back. 5–240.",
        )}
      </div>
      {withBackups && (
        <label className="check">
          <input
            type="checkbox"
            disabled={!admin}
            checked={r.backupFirst}
            onChange={(e) => setRemediation({ backupFirst: e.target.checked })}
          />
          Back the Server up first when it has no recent backup
        </label>
      )}
      <h4>Weekly Report</h4>
      <label className="check">
        <input
          type="checkbox"
          disabled={!admin}
          checked={policy.reports.weekly}
          onChange={(e) =>
            setPolicy({
              ...policy,
              reports: { ...policy.reports, weekly: e.target.checked },
            })
          }
        />
        Send the summary to the Alerters every week
      </label>
      <div className="form-grid">
        <Field label="Report day">
          <select
            disabled={!admin}
            value={policy.reports.day}
            onChange={(e) =>
              setPolicy({
                ...policy,
                reports: { ...policy.reports, day: Number(e.target.value) },
              })
            }
          >
            {dayNames.map((d, n) => (
              <option key={d} value={n}>
                {d}
              </option>
            ))}
          </select>
        </Field>
        {number("Report hour", policy.reports.hour, (n) =>
          setPolicy({ ...policy, reports: { ...policy.reports, hour: n } }),
        )}
      </div>
      <h4>AI Drafts</h4>
      <p className="muted">
        Claude writes drafts from the evidence here, never from secrets.
      </p>
      <HelpTip doc="vulnerabilities" section="AI drafts" className="muted">
        People review them; nothing runs from them.
      </HelpTip>
      <label className="check">
        <input
          type="checkbox"
          disabled={!admin}
          checked={policy.ai.enabled}
          onChange={(e) =>
            setPolicy({
              ...policy,
              ai: { ...policy.ai, enabled: e.target.checked },
            })
          }
        />
        Turn on AI drafts
      </label>
      <div className="form-grid">
        <Field label="Model">
          <input
            disabled={!admin}
            value={policy.ai.model}
            onChange={(e) =>
              setPolicy({
                ...policy,
                ai: { ...policy.ai, model: e.target.value },
              })
            }
          />
        </Field>
        <Field label="API address">
          <input
            disabled={!admin}
            value={policy.ai.baseUrl}
            onChange={(e) =>
              setPolicy({
                ...policy,
                ai: { ...policy.ai, baseUrl: e.target.value },
              })
            }
          />
        </Field>
        <Field label="Claude API key">
          <input
            type="password"
            autoComplete="off"
            disabled={!admin}
            placeholder={policy.ai.hasKey ? "Saved · leave empty to keep" : ""}
            value={policy.ai.apiKey ?? ""}
            onChange={(e) =>
              setPolicy({
                ...policy,
                ai: { ...policy.ai, apiKey: e.target.value },
              })
            }
          />
        </Field>
      </div>
      <label className="check">
        <input
          type="checkbox"
          disabled={!admin}
          checked={policy.ai.weekly}
          onChange={(e) =>
            setPolicy({
              ...policy,
              ai: { ...policy.ai, weekly: e.target.checked },
            })
          }
        />
        Draft a weekly report too
      </label>
      <h4>Access</h4>
      <HelpTip doc="vulnerabilities" className="muted">
        Limit people who are not administrators to some Servers.
      </HelpTip>
      <p className="muted">People not limited see every Server.</p>
      {people.map((p) => {
        const limited = p.id in policy.access;
        const envs = policy.access[p.id] ?? [];
        return (
          <fieldset
            key={p.id}
            className="access-row"
            aria-label={"Access of " + p.username}
          >
            <label className="check">
              <input
                type="checkbox"
                disabled={!admin}
                checked={limited}
                onChange={(e) => {
                  const access = { ...policy.access };
                  if (e.target.checked) access[p.id] = [];
                  else delete access[p.id];
                  setPolicy({ ...policy, access });
                }}
              />
              Limit {p.username}
            </label>
            {limited &&
              servers.map((s) => (
                <label className="check" key={s.id}>
                  <input
                    type="checkbox"
                    disabled={!admin}
                    checked={envs.includes(s.id)}
                    onChange={(e) =>
                      setPolicy({
                        ...policy,
                        access: {
                          ...policy.access,
                          [p.id]: e.target.checked
                            ? [...envs, s.id]
                            : envs.filter((x) => x !== s.id),
                        },
                      })
                    }
                  />
                  {s.name}
                </label>
              ))}
          </fieldset>
        );
      })}
      <h4>Retention (Days; 0 Keeps Forever)</h4>
      <div className="form-grid">
        {(
          [
            ["resolvedDays", "Resolved findings"],
            ["scanDays", "Scan history"],
            ["decisionDays", "Gate decisions"],
            ["runDays", "Remediation runs"],
            ["draftDays", "AI drafts"],
            ["reportDays", "Sent reports"],
            ["backupRunDays", "Backup run history"],
            ["planArchiveDays", "Idle remediation plans, then archived"],
            ["planDeleteDays", "Archived remediation plans"],
          ] as [keyof Policy["retention"], string][]
        )
          .filter(([k]) => withBackups || k !== "backupRunDays")
          .map(([k, label]) =>
            number(label, policy.retention[k], (n) =>
              setPolicy({
                ...policy,
                retention: { ...policy.retention, [k]: n },
              }),
            ),
          )}
      </div>
    </>
  );
}
