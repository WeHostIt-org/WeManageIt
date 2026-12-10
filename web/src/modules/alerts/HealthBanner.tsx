import { useEffect, useState } from "react";
import { AlertOctagon, AlertTriangle } from "lucide-react";
import { api, message } from "../../lib/api";
import { Ago, Panel, Status } from "../../components/workspace";
import { ErrorBox } from "../../components/ui";
import { poll } from "../../lib/poll";

export type HealthAlert = {
  id: number;
  level: "critical" | "warning" | "info";
  title: string;
  message: string;
  /** link shows more in the app, such as Core's own database live. */
  link?: string;
  startedAt: string;
  acknowledged: boolean;
  acknowledgedBy: string[];
};
export type HealthCheck = {
  key: string;
  title: string;
  ok: boolean;
  level?: string;
  detail: string;
  action?: string;
  link?: string;
  since?: string;
};
export type HealthReport = {
  checkedAt: string | null;
  checks: HealthCheck[];
  alerts: HealthAlert[];
};

// HealthBanner tells administrators, on every page, about critical
// failures of Core and its workers until they acknowledge them. The
// alerts stay open, in Alerts, until their condition clears.
export function HealthBanner({ onAlerts }: { onAlerts: () => void }) {
  const [alerts, setAlerts] = useState<HealthAlert[]>([]),
    [error, setError] = useState("");
  async function load() {
    try {
      const r = await api<HealthReport>("/health/instance");
      setAlerts(r.alerts.filter((a) => !a.acknowledged));
      setError("");
    } catch {
      // The banner stays quiet when health cannot be read; Alerts shows it.
    }
  }
  useEffect(() => {
    void load();
    return poll(load, 60000);
  }, []);
  if (alerts.length === 0) return null;
  const a = alerts[0];
  const Icon = a.level === "critical" ? AlertOctagon : AlertTriangle;
  return (
    <div className={"health-banner " + a.level} role="alert">
      <Icon size={18} aria-hidden="true" />
      <div>
        <strong>{a.title}</strong>
        <span>
          {a.message} <Ago at={a.startedAt} prefix="Since " />
          {alerts.length > 1 && ` · ${alerts.length - 1} more`}
        </span>
        {error && <span>{error}</span>}
      </div>
      <div className="health-banner-actions">
        {a.link && (
          <a className="button" href={a.link}>
            Open Live View
          </a>
        )}
        <button type="button" onClick={onAlerts}>
          Open Alerts
        </button>
        <button
          type="button"
          onClick={() =>
            void api<HealthReport>(
              `/health/instance/alerts/${a.id}/acknowledge`,
              "POST",
            )
              .then((r) => setAlerts(r.alerts.filter((x) => !x.acknowledged)))
              .catch((e) => setError(message(e)))
          }
        >
          Acknowledge
        </button>
      </div>
    </div>
  );
}

// InstanceHealth lists every check of Core and its workers as Core last
// saw it, failing ones first, with what to do about each.
export function InstanceHealth() {
  const [r, setR] = useState<HealthReport | null>(null),
    [error, setError] = useState("");
  useEffect(() => {
    const load = () =>
      api<HealthReport>("/health/instance")
        .then((v) => {
          setR(v);
          setError("");
        })
        .catch((e) => setError(message(e)));
    void load();
    return poll(load, 30000);
  }, []);
  if (!r) return error ? <ErrorBox error={error} /> : null;
  const failing = r.checks.filter((c) => !c.ok);
  return (
    <Panel
      title="Instance Health"
      className="instance-health"
      meta={
        r.checkedAt ? (
          <Ago at={r.checkedAt} prefix="Checked " />
        ) : (
          "Not checked yet"
        )
      }
    >
      <ErrorBox error={error} />
      {failing.length === 0 ? (
        <p>
          <Status tone="good">
            Core and its workers are healthy: {r.checks.length} checks pass
          </Status>
        </p>
      ) : (
        <ul className="instance-checks">
          {failing.map((c) => (
            <li key={c.key}>
              <Status tone={c.level === "critical" ? "bad" : "warn"}>
                {c.title}: {c.detail}
              </Status>
              {c.action && <p className="muted small">{c.action}</p>}
              {c.link && (
                <p className="small">
                  <a href={c.link}>Open Live View</a>
                </p>
              )}
              {c.since && (
                <small className="muted">
                  <Ago at={c.since} prefix="Since " />
                </small>
              )}
            </li>
          ))}
        </ul>
      )}
      {failing.length > 0 && r.checks.length > failing.length && (
        <p className="muted small">
          {r.checks.length - failing.length} other checks pass.
        </p>
      )}
    </Panel>
  );
}
