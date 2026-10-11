import { useEffect, useState, type FormEvent } from "react";
import { RefreshCw } from "lucide-react";
import { api, message } from "../../lib/api";
import {
  Badge,
  Empty,
  ErrorBox,
  Field,
  SectionTitle,
} from "../../components/ui";
import { JobDialog, type Job } from "../jobs/Executions";

type Target = { kind: "container" | "stack"; id: string; name: string };
type Status = {
  environmentId: string;
  environment: string;
  image: string;
  state: "current" | "available" | "local" | "error";
  remoteDigest: string;
  message: string;
  containers: string[];
  outdated: string[];
  targets: Target[];
  checkedAt: string;
  availableSince: string | null;
  pinning: {
    kind: "digest" | "version" | "floating" | "untagged";
    risk?: string;
    pinned?: string;
  };
};
type Policy = {
  id: string;
  kind: "container" | "stack";
  environmentId: string;
  environment: string;
  target: string;
  targetName: string;
  excluded: string[];
  owner: string;
};
type Event = {
  at: string;
  environment: string;
  kind: string;
  target: string;
  image: string;
  outcome: string;
  message: string;
  jobId: string;
};
type Overview = {
  settings: {
    enabled: boolean;
    intervalMinutes: number;
    notify: boolean;
    nextRun: string;
    lastRun: string | null;
    version: number;
  };
  images: Status[];
  risky: number;
  policies: Policy[];
  events: Event[];
};

const intervals: [number, string][] = [
  [15, "Every 15 minutes"],
  [60, "Every hour"],
  [360, "Every 6 hours"],
  [720, "Every 12 hours"],
  [1440, "Every day"],
  [10080, "Every week"],
];
const tones: Record<Status["state"], string> = {
  available: "warn",
  current: "good",
  local: "neutral",
  error: "bad",
};
const labels: Record<Status["state"], string> = {
  available: "Update available",
  current: "Current",
  local: "Built locally",
  error: "Check failed",
};
const outcomeTones: Record<string, string> = {
  found: "warn",
  queued: "good",
  notified: "good",
  skipped: "neutral",
  failed: "bad",
  "notify-failed": "bad",
  blocked: "bad",
};

// ImageUpdates shows which images containers run have newer registry
// digests, and configures the scheduled check, notifications and automatic
// updates.
export default function ImageUpdates({ admin }: { admin: boolean }) {
  const [data, setData] = useState<Overview | null>(null),
    [form, setForm] = useState({
      enabled: true,
      intervalMinutes: 360,
      notifyUrl: "",
      clearNotify: false,
    }),
    [job, setJob] = useState(""),
    [error, setError] = useState(""),
    [notice, setNotice] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      const d = await api<Overview>("/image-updates");
      setData(d);
      setForm((f) => ({
        ...f,
        enabled: d.settings.enabled,
        intervalMinutes: d.settings.intervalMinutes,
      }));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, []);
  async function act<T>(fn: () => Promise<T>, done?: (v: T) => void) {
    setBusy(true);
    setNotice("");
    try {
      const v = await fn();
      done?.(v);
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  function save(e: FormEvent) {
    e.preventDefault();
    if (!data) return;
    void act(
      () =>
        api("/image-updates/settings", "PUT", {
          ...form,
          version: data.settings.version,
        }),
      () => {
        setForm((f) => ({ ...f, notifyUrl: "", clearNotify: false }));
        setNotice("Image update settings saved.");
        void load();
      },
    );
  }
  const queue = (path: string, body: unknown) =>
    act(
      () => api<Job>(path, "POST", body),
      (j) => setJob(j.id),
    );
  const policyFor = (t: Target, environmentId: string) =>
    data?.policies.find(
      (p) =>
        p.kind === t.kind &&
        p.target === t.id &&
        (t.kind === "stack" || p.environmentId === environmentId),
    );
  function toggle(t: Target, environmentId: string) {
    const existing = policyFor(t, environmentId);
    void act(
      () =>
        existing
          ? api(`/image-updates/policies/${existing.id}`, "DELETE")
          : api("/image-updates/policies", "PUT", {
              kind: t.kind,
              environmentId,
              target: t.id,
              excluded: [],
            }),
      () => void load(),
    );
  }
  function exclude(p: Policy, value: string) {
    void act(
      () =>
        api("/image-updates/policies", "PUT", {
          kind: p.kind,
          environmentId: p.environmentId,
          target: p.target,
          excluded: value
            .split(",")
            .map((s) => s.trim())
            .filter(Boolean),
        }),
      () => {
        setNotice(`Excluded services saved for ${p.targetName}.`);
        void load();
      },
    );
  }
  const available = data?.images.filter((i) => i.state === "available") ?? [];
  return (
    <>
      {job && (
        <JobDialog
          id={job}
          onClose={() => {
            setJob("");
            void load();
          }}
        />
      )}
      <SectionTitle
        eyebrow="KEEP CURRENT"
        title="Image updates"
        description="Know when the images you run change in their registries, and update containers and stacks automatically where you choose."
        action={
          admin && (
            <button
              className="primary"
              disabled={busy}
              onClick={() =>
                void queue("/image-updates/check", { apply: true })
              }
            >
              <RefreshCw size={17} />
              Check now
            </button>
          )
        }
      />
      <ErrorBox error={error} />
      {notice && (
        <div className="success" role="status">
          {notice}
        </div>
      )}
      {data && (
        <>
          <section className="update-summary" aria-label="Update summary">
            <div>
              <span>Images with updates</span>
              <strong>{available.length}</strong>
              <small>
                {available.reduce((n, i) => n + i.outdated.length, 0)}{" "}
                container(s) run an older image
              </small>
            </div>
            <div>
              <span>Scheduled check</span>
              <strong>{data.settings.enabled ? "On" : "Off"}</strong>
              <small>
                {data.settings.enabled
                  ? `Next ${new Date(data.settings.nextRun).toLocaleString()}`
                  : "Only manual checks run"}
              </small>
            </div>
            <div>
              <span>Last check</span>
              <strong>
                {data.settings.lastRun
                  ? new Date(data.settings.lastRun).toLocaleDateString()
                  : "—"}
              </strong>
              <small>
                {data.settings.lastRun
                  ? new Date(data.settings.lastRun).toLocaleTimeString()
                  : "Not checked yet"}
              </small>
            </div>
          </section>
          {data.risky > 0 && (
            <p className="notice" role="note" aria-label="Floating tags">
              {data.risky} {data.risky === 1 ? "image is" : "images are"}{" "}
              referenced by a tag that moves, or by no tag. A redeploy can then
              run a different release than the one checked here. Pin them to a
              version, or to the digest shown.
            </p>
          )}
          {data.images.length === 0 ? (
            <Empty title="Nothing checked yet">
              The scheduled check compares the images your containers run with
              their registries. Run a check now to see the result.
            </Empty>
          ) : (
            <div className="table-wrap">
              <table aria-label="Images">
                <thead>
                  <tr>
                    <th>IMAGE</th>
                    <th>STATE</th>
                    <th>USED BY</th>
                    <th>AUTOMATIC UPDATES</th>
                  </tr>
                </thead>
                <tbody>
                  {data.images.map((s) => (
                    <tr key={s.environmentId + s.image}>
                      <td>
                        <strong className="mono">{s.image}</strong>{" "}
                        {s.pinning.risk && (
                          <span title={s.pinning.risk}>
                            <Badge tone="warn">
                              {s.pinning.kind === "untagged"
                                ? "No tag"
                                : "Floating tag"}
                            </Badge>
                          </span>
                        )}
                        <small>
                          {s.environment} · checked{" "}
                          {new Date(s.checkedAt).toLocaleString()}
                        </small>
                        {s.pinning.risk && <small>{s.pinning.risk}.</small>}
                        {s.pinning.risk && s.pinning.pinned && (
                          <small
                            className="mono"
                            title="Pinned to the digest last seen"
                          >
                            Pin: {s.pinning.pinned}
                          </small>
                        )}
                      </td>
                      <td>
                        <Badge tone={tones[s.state]}>{labels[s.state]}</Badge>
                        {s.state === "available" && s.availableSince && (
                          <small>
                            since{" "}
                            {new Date(s.availableSince).toLocaleDateString()}
                          </small>
                        )}
                        {s.state === "error" && (
                          <small className="connection-error">
                            {s.message}
                          </small>
                        )}
                      </td>
                      <td>
                        {s.containers.map((c) => (
                          <span
                            key={c}
                            className={
                              s.outdated.includes(c)
                                ? "update-chip outdated"
                                : "update-chip"
                            }
                            title={
                              s.outdated.includes(c)
                                ? "Runs the older image"
                                : undefined
                            }
                          >
                            {c}
                          </span>
                        ))}
                      </td>
                      <td>
                        {s.targets.length === 0 && (
                          <small className="muted">
                            Save the Compose project as a stack to update it
                          </small>
                        )}
                        {s.targets.map((t) => (
                          <div className="update-target" key={t.kind + t.id}>
                            <label className="check">
                              <input
                                type="checkbox"
                                disabled={!admin || busy}
                                checked={!!policyFor(t, s.environmentId)}
                                onChange={() => toggle(t, s.environmentId)}
                              />
                              {t.kind === "stack" ? "Stack " : ""}
                              {t.name}
                            </label>
                            {admin && s.state === "available" && (
                              <button
                                className="text-button"
                                disabled={busy}
                                onClick={() =>
                                  void queue("/image-updates/apply", {
                                    kind: t.kind,
                                    environmentId: s.environmentId,
                                    target: t.id,
                                  })
                                }
                              >
                                Update now
                              </button>
                            )}
                          </div>
                        ))}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          <div className="update-columns">
            <section className="panel">
              <h3>Schedule and notifications</h3>
              <form onSubmit={save}>
                <label className="check">
                  <input
                    type="checkbox"
                    disabled={!admin}
                    checked={form.enabled}
                    onChange={(e) =>
                      setForm({ ...form, enabled: e.target.checked })
                    }
                  />
                  Check every Docker environment on a schedule
                </label>
                <Field label="Frequency">
                  <select
                    disabled={!admin}
                    value={form.intervalMinutes}
                    onChange={(e) =>
                      setForm({
                        ...form,
                        intervalMinutes: Number(e.target.value),
                      })
                    }
                  >
                    {intervals.map(([v, l]) => (
                      <option key={v} value={v}>
                        {l}
                      </option>
                    ))}
                  </select>
                </Field>
                <Field
                  label="Notification webhook"
                  hint={
                    data.settings.notify
                      ? "A webhook is configured. Enter a new address to replace it."
                      : "Optional. New updates are posted as JSON with a text summary, which Slack, Mattermost and Discord webhooks accept."
                  }
                >
                  <input
                    type="url"
                    disabled={!admin}
                    placeholder="https://hooks.example.com/…"
                    value={form.notifyUrl}
                    onChange={(e) =>
                      setForm({ ...form, notifyUrl: e.target.value })
                    }
                  />
                </Field>
                {data.settings.notify && (
                  <label className="check">
                    <input
                      type="checkbox"
                      disabled={!admin}
                      checked={form.clearNotify}
                      onChange={(e) =>
                        setForm({ ...form, clearNotify: e.target.checked })
                      }
                    />
                    Stop sending notifications
                  </label>
                )}
                <p className="muted small">
                  Scheduled checks also run automatic updates. Each update runs
                  as the administrator who turned it on, once per new image.
                </p>
                {admin && (
                  <button className="primary" disabled={busy}>
                    Save settings
                  </button>
                )}
              </form>
            </section>
            <section className="panel">
              <h3>Automatic updates</h3>
              {data.policies.length === 0 ? (
                <p className="muted">
                  Turn automatic updates on for a container or stack in the
                  table above.
                </p>
              ) : (
                <ul className="policy-list">
                  {data.policies.map((p) => (
                    <li key={p.id}>
                      <div>
                        <strong>
                          {p.kind === "stack" ? "Stack " : ""}
                          {p.targetName}
                        </strong>
                        <small>
                          {p.environment} · turned on by {p.owner}
                        </small>
                      </div>
                      {p.kind === "stack" && (
                        <Field
                          label={`Services excluded from ${p.targetName}`}
                          hint="Comma separated. Excluded services are never updated automatically."
                        >
                          <input
                            disabled={!admin || busy}
                            defaultValue={p.excluded.join(", ")}
                            onBlur={(e) =>
                              e.target.value !== p.excluded.join(", ") &&
                              exclude(p, e.target.value)
                            }
                          />
                        </Field>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </section>
          </div>
          <section className="panel">
            <h3>Recent activity</h3>
            {data.events.length === 0 ? (
              <p className="muted">No updates found or applied yet.</p>
            ) : (
              <ul className="update-events" aria-label="Update activity">
                {data.events.map((e, i) => (
                  <li key={i}>
                    <Badge tone={outcomeTones[e.outcome] ?? "neutral"}>
                      {e.outcome}
                    </Badge>
                    <span>
                      {e.message}
                      {e.environment && <small> · {e.environment}</small>}
                    </span>
                    <time>{new Date(e.at).toLocaleString()}</time>
                    {e.jobId && admin && (
                      <button
                        className="text-button"
                        onClick={() => setJob(e.jobId)}
                      >
                        Execution
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </section>
        </>
      )}
    </>
  );
}
