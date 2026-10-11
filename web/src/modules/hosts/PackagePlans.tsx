import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";

type Pending = {
  name: string;
  current: string;
  available: string;
  security: boolean;
};
type Window = {
  name: string;
  days: number[];
  start: string;
  end: string;
  timezone: string;
};
type Settings = {
  windows: Window[];
  requireWindow: boolean;
  rebootMinutes: number;
  version: number;
  open: boolean;
  nextWindow: string | null;
};
type Run = {
  id: string;
  status: string;
  jobId: string;
  requestedBy: string;
  override: string;
  scheduledFor: string | null;
  finishedAt: string | null;
  message: string;
  createdAt: string;
  evidence: {
    gate: string;
    upgraded: string[] | null;
    remaining: string[] | null;
    rebootRequired: boolean;
    rebooted: boolean;
    bootBefore: string | null;
    bootAfter: string | null;
    rebootRequiredAfter: boolean;
    procedureState: string;
    verified: boolean;
  };
};
type Plan = {
  id: string;
  packages: Pending[];
  reboot: string;
  procedureId: string;
  commands: string[];
  digest: string;
  createdBy: string;
  createdAt: string;
  stale: boolean;
  runs: Run[];
};
type Procedure = { id: string; name: string };

const dayNames = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const tones: Record<string, string> = {
  succeeded: "good",
  failed: "bad",
  running: "warn",
  queued: "neutral",
  scheduled: "neutral",
  cancelled: "neutral",
};

// PackagePlans reviews pending package updates into a plan (packages, the
// exact commands, a restart and a verifying Procedure) and runs it now or
// in the next maintenance window, with each run's evidence.
export function PackagePlans({
  environment,
  pending,
  checkedAt,
  onChange,
}: {
  environment: string;
  pending: Pending[];
  checkedAt: string;
  onChange: () => void;
}) {
  const [plans, setPlans] = useState<Plan[]>([]),
    [settings, setSettings] = useState<Settings | null>(null),
    [procedures, setProcedures] = useState<Procedure[]>([]),
    [selected, setSelected] = useState<string[]>([]),
    [reboot, setReboot] = useState("if-required"),
    [procedure, setProcedure] = useState(""),
    [reason, setReason] = useState(""),
    [job, setJob] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      const [p, s] = await Promise.all([
        api<Plan[]>(`/environments/${environment}/host/update-plans`),
        api<Settings>("/host-updates/settings"),
      ]);
      setPlans(p);
      setSettings(s);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Procedure[]>("/procedures")
      .then(setProcedures)
      .catch(() => {});
  }, [environment, checkedAt]);
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await fn();
      setNotice(done);
      setError("");
      await load();
      onChange();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const review = () =>
    act(
      () =>
        api(`/environments/${environment}/host/update-plans`, "POST", {
          packages: selected,
          reboot,
          procedureId: procedure,
        }),
      "Plan ready to review.",
    );
  const run = (p: Plan, when: "now" | "window") =>
    act(
      async () => {
        const res = await api<Job & { scheduledFor?: string }>(
          `/host-update-plans/${p.id}/run`,
          "POST",
          { digest: p.digest, when, override: reason },
        );
        if (when === "now") setJob(res.id);
      },
      when === "now"
        ? "Package update started."
        : "Scheduled for the next window.",
    );
  const latest = plans[0];
  const active = plans.some((p) =>
    p.runs.some((r) => ["scheduled", "queued", "running"].includes(r.status)),
  );
  return (
    <div aria-label="Reviewed package updates" role="group">
      <h3>Update packages</h3>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      {pending.length > 0 && (
        <fieldset className="backup-source">
          <legend>Review an update</legend>
          <div className="automation-days" aria-label="Packages to update">
            {pending.slice(0, 500).map((u) => (
              <label className="check" key={u.name}>
                <input
                  type="checkbox"
                  checked={selected.includes(u.name)}
                  onChange={(e) =>
                    setSelected(
                      e.target.checked
                        ? [...selected, u.name]
                        : selected.filter((n) => n !== u.name),
                    )
                  }
                />
                {u.name}
              </label>
            ))}
          </div>
          <p className="muted small">
            {selected.length === 0
              ? `All ${pending.length} pending packages.`
              : `${selected.length} selected.`}
          </p>
          <div className="form-grid">
            <Field label="Restart">
              <select
                value={reboot}
                onChange={(e) => setReboot(e.target.value)}
              >
                <option value="if-required">
                  When the server asks for one
                </option>
                <option value="always">Always</option>
                <option value="never">Never</option>
              </select>
            </Field>
            <Field
              label="Verify with a Procedure"
              hint="Runs after the upgrade (and restart); the update fails if it fails."
            >
              <select
                value={procedure}
                onChange={(e) => setProcedure(e.target.value)}
              >
                <option value="">None</option>
                {procedures.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name}
                  </option>
                ))}
              </select>
            </Field>
          </div>
          <button disabled={busy} onClick={() => void review()}>
            Review plan
          </button>
        </fieldset>
      )}
      {latest && (
        <section aria-label="Latest plan">
          <p>
            <strong>Plan</strong> by {latest.createdBy} ·{" "}
            {new Date(latest.createdAt).toLocaleString()} ·{" "}
            {latest.packages.length} package(s) · restart {latest.reboot}
            {latest.stale && (
              <>
                {" "}
                <Badge tone="warn">Stale</Badge> a newer check replaced the one
                it reviewed
              </>
            )}
          </p>
          <pre className="mono" aria-label="Plan commands">
            {latest.commands.map((c) => "$ " + c).join("\n")}
          </pre>
          {!latest.stale && !active && (
            <div className="row">
              {settings?.requireWindow && !settings.open && (
                <input
                  aria-label="Reason to run outside the windows"
                  placeholder="Reason to run outside the maintenance windows"
                  value={reason}
                  onChange={(e) => setReason(e.target.value)}
                />
              )}
              <button
                className="primary"
                disabled={busy}
                onClick={() => void run(latest, "now")}
              >
                Run now
              </button>
              {settings && !settings.open && settings.nextWindow && (
                <button
                  disabled={busy}
                  onClick={() => void run(latest, "window")}
                >
                  Run in the next window (
                  {new Date(settings.nextWindow).toLocaleString()})
                </button>
              )}
            </div>
          )}
        </section>
      )}
      {plans.some((p) => p.runs.length > 0) && (
        <ul className="update-events" aria-label="Package update runs">
          {plans.flatMap((p) =>
            p.runs.map((r) => (
              <li key={r.id}>
                <Badge tone={tones[r.status] ?? "neutral"}>{r.status}</Badge>
                <span>
                  {(r.evidence.upgraded ?? []).join(", ") ||
                    p.packages.map((u) => u.name).join(", ")}
                  {r.evidence.rebooted &&
                    ` · restarted (up since ${new Date(r.evidence.bootAfter!).toLocaleString()})`}
                  {r.evidence.procedureState &&
                    ` · Procedure ${r.evidence.procedureState}`}
                  {r.evidence.verified && " · verified"}
                  {(r.evidence.remaining ?? []).length > 0 &&
                    ` · still pending: ${r.evidence.remaining!.join(", ")}`}
                  {r.evidence.gate && ` · backup gate ${r.evidence.gate}`}
                  {r.override && ` · outside the windows: ${r.override}`}
                  {r.status === "scheduled" && r.scheduledFor && (
                    <> · starts {new Date(r.scheduledFor).toLocaleString()}</>
                  )}
                  {r.status === "failed" && <small> · {r.message}</small>}
                  <small> · {r.requestedBy}</small>
                </span>
                <time>{new Date(r.createdAt).toLocaleString()}</time>
                {r.jobId && (
                  <button
                    className="text-button"
                    onClick={() => setJob(r.jobId)}
                  >
                    Execution
                  </button>
                )}
                {r.status === "scheduled" && (
                  <button
                    className="text-button"
                    disabled={busy}
                    onClick={() =>
                      void act(
                        () => api(`/host-update-runs/${r.id}/cancel`, "POST"),
                        "Cancelled.",
                      )
                    }
                  >
                    Cancel
                  </button>
                )}
              </li>
            )),
          )}
        </ul>
      )}
      {settings && (
        <WindowSettings
          settings={settings}
          busy={busy}
          save={(s) =>
            act(
              () =>
                api("/host-updates/settings", "PUT", {
                  windows: s.windows,
                  requireWindow: s.requireWindow,
                  rebootMinutes: s.rebootMinutes,
                  version: s.version,
                }),
              "Maintenance windows saved.",
            )
          }
        />
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </div>
  );
}

// WindowSettings edits the maintenance windows package updates run in.
function WindowSettings({
  settings,
  busy,
  save,
}: {
  settings: Settings;
  busy: boolean;
  save: (s: Settings) => void;
}) {
  const [s, set] = useState(settings);
  useEffect(() => set(settings), [settings]);
  const setWindow = (i: number, change: Partial<Window>) =>
    set({
      ...s,
      windows: s.windows.map((w, j) => (j === i ? { ...w, ...change } : w)),
    });
  return (
    <details>
      <summary>
        Maintenance windows ·{" "}
        {settings.open
          ? "open now"
          : settings.nextWindow
            ? "next " + new Date(settings.nextWindow).toLocaleString()
            : "none"}
      </summary>
      {s.windows.map((w, i) => (
        <fieldset
          key={i}
          className="backup-source"
          aria-label={"Window " + (i + 1)}
        >
          <div className="form-grid">
            <Field label="Window name">
              <input
                value={w.name}
                onChange={(e) => setWindow(i, { name: e.target.value })}
              />
            </Field>
            <Field label="Window timezone">
              <input
                value={w.timezone}
                onChange={(e) => setWindow(i, { timezone: e.target.value })}
              />
            </Field>
            <Field label="Starts">
              <input
                type="time"
                value={w.start}
                onChange={(e) => setWindow(i, { start: e.target.value })}
              />
            </Field>
            <Field label="Ends">
              <input
                type="time"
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
            <button
              type="button"
              onClick={() =>
                set({ ...s, windows: s.windows.filter((_, j) => j !== i) })
              }
            >
              Remove
            </button>
          </div>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() =>
          set({
            ...s,
            windows: [
              ...s.windows,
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
        Add window
      </button>
      <label className="check">
        <input
          type="checkbox"
          checked={s.requireWindow}
          onChange={(e) => set({ ...s, requireWindow: e.target.checked })}
        />
        Run package updates only in these windows, unless given a reason
      </label>
      <Field label="Allow for a restart (minutes)">
        <input
          type="number"
          min={2}
          max={120}
          value={s.rebootMinutes}
          onChange={(e) => set({ ...s, rebootMinutes: Number(e.target.value) })}
        />
      </Field>
      <button disabled={busy} onClick={() => save(s)}>
        Save windows
      </button>
    </details>
  );
}
