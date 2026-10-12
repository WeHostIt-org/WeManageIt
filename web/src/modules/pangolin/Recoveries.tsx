import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, ErrorBox } from "../../components/ui";

type Recovery = {
  id: string;
  name: string;
  resourceId: number;
  spec: {
    restorePlanId: string;
    container?: string;
    service?: string;
    drill: boolean;
    target?: { siteId: number; ip: string; port: number };
  };
  approval: string;
  approvedBy: string;
  createdBy: string;
  version: number;
  state: string;
  report: string[];
  record: {
    snapshot: string;
    oldTargets: string[];
    newTarget: string;
    seconds: number;
  } | null;
  rolledBackAt: string | null;
};

const stateTone = (s: string) =>
  s === "switched" || s === "drilled"
    ? "good"
    : s === "failed"
      ? "bad"
      : "neutral";

// Recoveries restore an application on another server from a reviewed
// backup restore plan and, once it is healthy, move a Pangolin resource to
// it. Drills stop before Pangolin and are never exposed. Recoveries are
// planned through the API (POST /api/pangolin/recoveries) from a restore
// plan reviewed under Backups.
export function PangolinRecoveries({ connectionId }: { connectionId: string }) {
  const [items, setItems] = useState<Recovery[]>([]),
    [note, setNote] = useState(""),
    [error, setError] = useState("");
  function load() {
    void api<Recovery[]>(`/pangolin/connections/${connectionId}/recoveries`)
      .then(setItems)
      .catch((e) => setError(message(e)));
  }
  useEffect(load, [connectionId]);
  async function act(x: Recovery, what: "approve" | "run" | "rollback") {
    try {
      if (what === "approve") {
        await api(`/pangolin/recoveries/${x.id}/decision`, "POST", {
          approve: true,
          version: x.version,
        });
      } else {
        const job = await api<{ id: string }>(
          `/pangolin/recoveries/${x.id}/run${what === "rollback" ? "?rollback=true" : ""}`,
          "POST",
        );
        setNote(
          (what === "run" ? "Running " : "Rolling back ") +
            x.name +
            " as execution " +
            job.id.slice(0, 8),
        );
      }
      setError("");
      load();
    } catch (e) {
      setError(message(e));
    }
  }
  if (items.length === 0 && !error) return null;
  return (
    <section className="panel" aria-label="Recoveries">
      <h3>Recoveries</h3>
      <ErrorBox error={error} />
      {note && <p role="status">{note}</p>}
      <ul className="update-events">
        {items.map((x) => (
          <li key={x.id}>
            <strong>{x.name}</strong>{" "}
            {x.spec.drill ? (
              <Badge tone="neutral">drill</Badge>
            ) : (
              <Badge tone={x.approval === "approved" ? "good" : "warn"}>
                {x.approval}
              </Badge>
            )}{" "}
            <Badge tone={stateTone(x.state)}>{x.state}</Badge>
            <div className="muted">
              {x.spec.container || x.spec.service} from restore plan{" "}
              {x.spec.restorePlanId.slice(0, 8)}
              {x.spec.target &&
                ` → ${x.spec.target.ip}:${x.spec.target.port} via site ${x.spec.target.siteId}`}
            </div>
            {x.record && (
              <div className="muted">
                Backup {x.record.snapshot.slice(0, 8)}
                {x.record.oldTargets.length > 0 &&
                  ` · from ${x.record.oldTargets.join(", ")}`}
                {x.record.newTarget && ` · to ${x.record.newTarget}`} ·{" "}
                {Math.round(x.record.seconds)} s
                {x.rolledBackAt && " · rolled back"}
              </div>
            )}
            <div className="toolbar">
              {!x.spec.drill && x.approval === "pending" && (
                <button onClick={() => void act(x, "approve")}>Approve</button>
              )}
              {(x.spec.drill || x.approval === "approved") &&
                x.state !== "switched" &&
                x.state !== "drilled" && (
                  <button onClick={() => void act(x, "run")}>Run</button>
                )}
              {x.state === "switched" && !x.rolledBackAt && (
                <button onClick={() => void act(x, "rollback")}>
                  Roll back
                </button>
              )}
            </div>
            {x.report.length > 0 && (
              <details>
                <summary>Report</summary>
                <ul>
                  {x.report.map((line, i) => (
                    <li key={i}>{line}</li>
                  ))}
                </ul>
              </details>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
