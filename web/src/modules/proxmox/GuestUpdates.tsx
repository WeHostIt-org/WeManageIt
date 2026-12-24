import { useEffect, useState } from "react";
import { api, message, type Environment } from "../../lib/api";
import { Badge, ErrorBox, Field } from "../../components/ui";
import {
  WindowsEditor,
  type Window,
} from "../../components/MaintenanceWindows";
import { useLive } from "../../lib/live";
import { JobDialog, type Job } from "../jobs/Executions";
import { formatDateTime } from "../../lib/datetime";
import { SettingScope } from "../../components/SettingsSection";

type Guest = {
  vmid: number;
  name: string;
  type: string;
  status: string;
  template: boolean;
};
type Settings = {
  secondApprover: boolean;
  windows: Window[];
  requireWindow: boolean;
  healthSeconds: number;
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
  createdAt: string;
  report: {
    approval: string;
    gate: string;
    snapshot: string;
    upgraded: boolean;
    rebooted: boolean;
    health: string[] | null;
    healthy: boolean;
    rolledBack: boolean;
    recovered: boolean;
    message: string;
    seconds: number;
  };
};
type Plan = {
  id: string;
  vmid: number;
  guest: string;
  type: string;
  method: string;
  reboot: string;
  commands: string[];
  digest: string;
  createdBy: string;
  createdAt: string;
  approval: string;
  approvedBy: string;
  note: string;
  runs: Run[];
};

const tones: Record<string, string> = {
  succeeded: "good",
  approved: "good",
  failed: "bad",
  rejected: "bad",
  "rolled-back": "warn",
  pending: "warn",
  running: "warn",
};

// GuestUpdates plans updates of a cluster's guests, has another
// administrator approve them, runs them with a snapshot, health checks and
// rollback, and shows each run's recovery report.
export function GuestUpdates({
  cluster,
  guests,
}: {
  cluster: string;
  guests: Guest[];
}) {
  const [plans, setPlans] = useState<Plan[]>([]),
    [settings, setSettings] = useState<Settings | null>(null),
    [servers, setServers] = useState<Environment[]>([]),
    [form, setForm] = useState({
      vmid: 0,
      method: "guest-agent",
      environmentId: "",
      reboot: "if-required",
      healthUrl: "",
      rollback: true,
    }),
    [reason, setReason] = useState(""),
    [job, setJob] = useState(""),
    [notice, setNotice] = useState(""),
    [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      const [p, s] = await Promise.all([
        api<Plan[]>(`/proxmox/${cluster}/update-plans`),
        api<Settings>("/proxmox-updates/settings"),
      ]);
      setPlans(p);
      setSettings(s);
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
    void api<Environment[]>("/environments")
      .then(setServers)
      .catch(() => {});
  }, [cluster]);
  // Only the plans follow changes: a new settings copy would discard
  // unsaved window edits.
  useLive(
    [
      `api:/proxmox/${cluster}/update-plans`,
      "api:/proxmox-update-plans",
      ...(job ? [`job:${job}`] : []),
    ],
    async () => setPlans(await api<Plan[]>(`/proxmox/${cluster}/update-plans`)),
  );
  async function act(fn: () => Promise<unknown>, done: string) {
    setBusy(true);
    try {
      await fn();
      setNotice(done);
      setError("");
      await load();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  const candidates = guests.filter((g) => !g.template);
  const vmid = form.vmid || candidates[0]?.vmid || 0;
  return (
    <section aria-label="Guest updates">
      <h3>Guest Updates</h3>
      <ErrorBox error={error} />
      {notice && <p role="status">{notice}</p>}
      <fieldset className="backup-source">
        <legend>Plan an update</legend>
        <div className="form-grid">
          <Field label="Guest">
            <select
              value={vmid}
              onChange={(e) =>
                setForm({ ...form, vmid: Number(e.target.value) })
              }
            >
              {candidates.map((g) => (
                <option key={g.vmid} value={g.vmid}>
                  {g.vmid} {g.name} ({g.type === "qemu" ? "VM" : "LXC"})
                </option>
              ))}
            </select>
          </Field>
          <Field
            helpDoc="proxmox"
            label="Update through"
            hint="Virtual machines need the QEMU guest agent; LXC containers need a WeManageIt agent."
          >
            <select
              value={form.method}
              onChange={(e) => setForm({ ...form, method: e.target.value })}
            >
              <option value="guest-agent">QEMU guest agent</option>
              <option value="agent">WeManageIt agent in the guest</option>
            </select>
          </Field>
          {form.method === "agent" && (
            <Field label="Server of the guest's agent">
              <select
                value={form.environmentId}
                onChange={(e) =>
                  setForm({ ...form, environmentId: e.target.value })
                }
              >
                <option value="">Choose…</option>
                {servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Restart the guest">
            <select
              value={form.reboot}
              onChange={(e) => setForm({ ...form, reboot: e.target.value })}
            >
              <option value="if-required">When it asks for one</option>
              <option value="always">Always</option>
              <option value="never">Never</option>
            </select>
          </Field>
          <Field
            helpDoc="proxmox"
            label="Health address"
            hint="Optional. Must answer 2xx or 3xx within the health window."
          >
            <input
              type="url"
              placeholder="https://app.example.com/health"
              value={form.healthUrl}
              onChange={(e) => setForm({ ...form, healthUrl: e.target.value })}
            />
          </Field>
        </div>
        <label className="check">
          <input
            type="checkbox"
            checked={form.rollback}
            onChange={(e) => setForm({ ...form, rollback: e.target.checked })}
          />
          Roll back to the snapshot when the update or its health checks fail
        </label>
        <button
          disabled={busy || !vmid}
          onClick={() =>
            void act(
              () =>
                api(`/proxmox/${cluster}/update-plans`, "POST", {
                  ...form,
                  vmid,
                }),
              "Plan ready for approval.",
            )
          }
        >
          Plan Update
        </button>
      </fieldset>
      {plans.length > 0 && (
        <ul className="update-events" aria-label="Guest update plans">
          {plans.map((p) => (
            <li key={p.id}>
              <Badge tone={tones[p.approval] ?? "neutral"}>{p.approval}</Badge>
              <span>
                <strong>
                  {p.vmid} {p.guest}
                </strong>{" "}
                ·{" "}
                {p.method === "guest-agent"
                  ? "guest agent"
                  : "WeManageIt agent"}{" "}
                · planned by {p.createdBy}
                {p.approvedBy && ` · ${p.approval} by ${p.approvedBy}`}
                {p.note && `: ${p.note}`}
                <pre className="mono" aria-label={"Steps of " + p.guest}>
                  {p.commands.join("\n")}
                </pre>
                {p.runs.map((r) => (
                  <span
                    key={r.id}
                    className="block"
                    aria-label="Recovery report"
                  >
                    <Badge tone={tones[r.status] ?? "neutral"}>
                      {r.status}
                    </Badge>{" "}
                    {r.report.snapshot && `snapshot ${r.report.snapshot} · `}
                    {r.report.upgraded && "upgraded · "}
                    {r.report.rebooted && "restarted · "}
                    {r.report.healthy && "healthy · "}
                    {r.report.rolledBack &&
                      (r.report.recovered
                        ? "rolled back and recovered · "
                        : "rollback failed · ")}
                    {r.report.gate && `backup gate ${r.report.gate} · `}
                    {r.override && `outside the windows: ${r.override} · `}
                    {r.report.message}
                    {(r.report.health ?? []).length > 0 &&
                      !r.report.healthy &&
                      ` (${r.report.health!.join("; ")})`}
                    {r.jobId && (
                      <button onClick={() => setJob(r.jobId)}>Execution</button>
                    )}
                  </span>
                ))}
              </span>
              <time>{formatDateTime(p.createdAt)}</time>
              {p.approval === "pending" && (
                <div className="row">
                  <button
                    disabled={busy}
                    onClick={() =>
                      void act(
                        () =>
                          api(
                            `/proxmox-update-plans/${p.id}/decision`,
                            "POST",
                            {
                              approve: true,
                            },
                          ),
                        "Approved.",
                      )
                    }
                  >
                    Approve
                  </button>
                  <button
                    disabled={busy}
                    onClick={() =>
                      void act(
                        () =>
                          api(
                            `/proxmox-update-plans/${p.id}/decision`,
                            "POST",
                            {
                              approve: false,
                            },
                          ),
                        "Rejected.",
                      )
                    }
                  >
                    Reject
                  </button>
                </div>
              )}
              {p.approval === "approved" && (
                <div className="row">
                  {settings?.requireWindow && !settings.open && (
                    <input
                      aria-label={"Reason to update " + p.guest + " now"}
                      placeholder="Reason to run outside the maintenance windows"
                      value={reason}
                      onChange={(e) => setReason(e.target.value)}
                    />
                  )}
                  <button
                    className="primary"
                    disabled={busy}
                    onClick={() =>
                      void act(async () => {
                        const j = await api<Job>(
                          `/proxmox-update-plans/${p.id}/run`,
                          "POST",
                          { digest: p.digest, override: reason },
                        );
                        setJob(j.id);
                      }, "Update started.")
                    }
                  >
                    Update {p.guest}
                  </button>
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {settings && (
        <UpdateSettings
          settings={settings}
          busy={busy}
          save={(s) =>
            act(
              () =>
                api("/proxmox-updates/settings", "PUT", {
                  secondApprover: s.secondApprover,
                  windows: s.windows,
                  requireWindow: s.requireWindow,
                  healthSeconds: s.healthSeconds,
                  rebootMinutes: s.rebootMinutes,
                  version: s.version,
                }),
              "Guest update rules saved.",
            )
          }
        />
      )}
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </section>
  );
}

// UpdateSettings edits the approval rule, windows and timings.
function UpdateSettings({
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
      <summary>Approval, Windows and Health Rules</summary>
      <SettingScope scope="instance" value={s} saved={settings} />
      <label className="check">
        <input
          type="checkbox"
          checked={s.secondApprover}
          onChange={(e) => set({ ...s, secondApprover: e.target.checked })}
        />
        Another administrator approves each plan
      </label>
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
        Update guests only in these windows, unless given a reason
      </label>
      <div className="form-grid">
        <Field label="Health Window (Seconds)">
          <input
            type="number"
            min={10}
            max={3600}
            value={s.healthSeconds}
            onChange={(e) =>
              set({ ...s, healthSeconds: Number(e.target.value) })
            }
          />
        </Field>
        <Field label="Allow for a Restart (Minutes)">
          <input
            type="number"
            min={2}
            max={60}
            value={s.rebootMinutes}
            onChange={(e) =>
              set({ ...s, rebootMinutes: Number(e.target.value) })
            }
          />
        </Field>
      </div>
      <button disabled={busy} onClick={() => save(s)}>
        Save Rules
      </button>
    </details>
  );
}
