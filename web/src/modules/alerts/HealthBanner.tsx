import { useState } from "react";
import { AlertOctagon, AlertTriangle } from "lucide-react";
import { api, message } from "../../lib/api";
import { Ago, Panel, Status } from "../../components/workspace";
import { ErrorBox } from "../../components/ui";
import {
  bannerReading,
  showReport,
  useInstanceHealth,
  type BannerReading,
  type HealthReport,
} from "./health";

// HealthBanner tells administrators, on every page, about critical
// failures of Core and its workers until they acknowledge them. The
// alerts stay open, in Alerts, until their condition clears. It names what
// the check reads now, from the report the Instance Health panel shows.
export function HealthBanner({ onAlerts }: { onAlerts: () => void }) {
  // The banner stays quiet when health cannot be read; Alerts shows it.
  const { data } = useInstanceHealth();
  const [error, setError] = useState("");
  const b = bannerReading(data);
  if (!b) return null;
  return (
    <BannerView
      reading={b}
      error={error}
      onAlerts={onAlerts}
      onAcknowledge={() =>
        void api<HealthReport>(
          `/health/instance/alerts/${b.alert.id}/acknowledge`,
          "POST",
        )
          .then((r) => {
            showReport(r);
            setError("");
          })
          .catch((e) => setError(message(e)))
      }
    />
  );
}

export function BannerView({
  reading: b,
  error = "",
  onAlerts,
  onAcknowledge,
}: {
  reading: BannerReading;
  error?: string;
  onAlerts: () => void;
  onAcknowledge: () => void;
}) {
  const Icon = b.level === "critical" ? AlertOctagon : AlertTriangle;
  return (
    <div className={"health-banner " + b.level} role="alert">
      <Icon size={18} aria-hidden="true" />
      <div>
        <strong>{b.title}</strong>
        <span>
          {b.message}{" "}
          {b.checkedAt && (
            <>
              <Ago at={b.checkedAt} prefix="Checked " />
              {" · "}
            </>
          )}
          <Ago at={b.alert.startedAt} prefix="Alert opened " />
          {b.more > 0 && ` · ${b.more} more`}
        </span>
        {error && <span>{error}</span>}
      </div>
      <div className="health-banner-actions">
        {b.link && (
          <a className="button" href={b.link}>
            Open Live View
          </a>
        )}
        <button type="button" onClick={onAlerts}>
          Open Alerts
        </button>
        <button type="button" onClick={onAcknowledge}>
          Acknowledge
        </button>
      </div>
    </div>
  );
}

// InstanceHealth lists every check of Core and its workers as Core last
// saw it, failing ones first, with what to do about each.
export function InstanceHealth() {
  const { data: r, error: failed } = useInstanceHealth();
  const error = failed ? message(failed) : "";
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
