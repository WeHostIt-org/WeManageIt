import { Button } from "../../components/Button";
import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";
import { useLive } from "../../lib/live";
import { JobDialog, type Job } from "../jobs/Executions";
import {
  WindowsEditor,
  type Window,
} from "../../components/MaintenanceWindows";
import { formatDateTime } from "../../lib/datetime";
import { SettingScope } from "../../components/SettingsSection";

type Pending = {
  name: string;
  current: string;
  available: string;
  security: boolean;
  title?: string;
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
  windows = false,
  pending,
  checkedAt,
  onChange,
}: {
  environment: string;
  windows?: boolean;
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
  // Only the plans follow changes: a new settings copy would discard
  // unsaved window edits.
  useLive(
    [
      `api:/environments/${environment}/host/update-plans`,
      "api:/host-update-runs",
      ...(job ? [`job:${job}`] : []),
    ],
    async () =>
      setPlans(
        await api<Plan[]>(`/environments/${environment}/host/update-plans`),
      ),
  );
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
      <h3>{windows ? "Install Updates" : "Update Packages"}</h3>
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
                {u.title || u.name}
              </label>
            ))}
          </div>
          <p className="muted small">
            {selected.length === 0
              ? pending.length === 1
                ? "The one that is pending."
                : `All ${pending.length} pending ${windows ? "updates" : "packages"}.`
              : `${selected.length} selected.`}
          </p>
          <div className="form-grid">
            <Field label="Restart">
              <select
                value={reboot}
                onChange={(e) => setReboot(e.target.value)}
              >
                <option value="if-required">
                  {windows
                    ? "When Windows asks for one"
                    : "When the Server asks for one"}
                </option>
                <option value="always">Always</option>
                <option value="never">Never</option>
              </select>
            </Field>
            <Field
              helpDoc="hosts"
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
            Review Plan
          </button>
        </fieldset>
      )}
      {latest && (
        <section aria-label="Latest plan">
          <p>
            <strong>Plan</strong> by {latest.createdBy} ·{" "}
            {formatDateTime(latest.createdAt)} · {latest.packages.length}{" "}
            {windows ? "update(s)" : "package(s)"} · restart {latest.reboot}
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
              <Button
                busyLabel="Running…"
                className="primary"
                disabled={busy}
                onClick={() => run(latest, "now")}
              >
                Run Now
              </Button>
              {settings && !settings.open && settings.nextWindow && (
                <button
                  disabled={busy}
                  onClick={() => void run(latest, "window")}
                >
                  Run in the Next Window ({formatDateTime(settings.nextWindow)})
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
                    ` · restarted (up since ${formatDateTime(r.evidence.bootAfter!)})`}
                  {r.evidence.procedureState &&
                    ` · Procedure ${r.evidence.procedureState}`}
                  {r.evidence.verified && " · verified"}
                  {(r.evidence.remaining ?? []).length > 0 &&
                    ` · still pending: ${r.evidence.remaining!.join(", ")}`}
                  {r.evidence.gate && ` · backup gate ${r.evidence.gate}`}
                  {r.override && ` · outside the windows: ${r.override}`}
                  {r.status === "scheduled" && r.scheduledFor && (
                    <> · starts {formatDateTime(r.scheduledFor)}</>
                  )}
                  {r.status === "failed" && <small> · {r.message}</small>}
                  <small> · {r.requestedBy}</small>
                </span>
                <time>{formatDateTime(r.createdAt)}</time>
                {r.jobId && (
                  <button onClick={() => setJob(r.jobId)}>Execution</button>
                )}
                {r.status === "scheduled" && (
                  <button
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
  return (
    <details>
      <summary>
        Maintenance Windows ·{" "}
        {settings.open
          ? "open now"
          : settings.nextWindow
            ? "next " + formatDateTime(settings.nextWindow)
            : "none"}
      </summary>
      <SettingScope scope="instance" value={s} saved={settings} />

      <WindowsEditor
        windows={s.windows}
        onChange={(windows) => set({ ...s, windows })}
      />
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
        Save Windows
      </button>
    </details>
  );
}
