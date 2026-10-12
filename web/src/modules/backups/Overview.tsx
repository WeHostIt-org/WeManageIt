import { useEffect, useState } from "react";
import { api, message } from "../../lib/api";
import { Badge, Empty, ErrorBox } from "../../components/ui";
import { JobDialog } from "../jobs/Executions";
import { size } from "./format";

type Dashboard = {
  policies: number;
  enabledPolicies: number;
  servers: number;
  repositories: number;
  snapshots: number;
  storedBytes: number;
  measured: number;
  trend: {
    day: string;
    succeeded: number;
    partial: number;
    failed: number;
    bytesAdded: number;
  }[];
  recent: {
    id: string;
    policyId: string;
    policyName: string;
    server: string;
    trigger: string;
    status: string;
    error: string;
    startedAt: string;
    finishedAt: string | null;
    jobId: string;
    bytesAdded: number;
  }[];
  attention: {
    policyId: string;
    policyName: string;
    server: string;
    reason: string;
    lastRun: string | null;
  }[];
};

type RestoreTest = {
  id: string;
  snapshot: string;
  repository: string;
  policy: string;
  server: string;
  jobId: string;
  status: string;
  verified: number;
  verifiedBytes: number;
  error: string;
  startedAt: string;
  checks: { name: string; status: string }[];
  evidence: { totalSeconds: number; manifestDigest: string } | null;
};

const tones: Record<string, string> = {
  succeeded: "good",
  partial: "warn",
  failed: "bad",
  interrupted: "bad",
  running: "neutral",
};
const colors = {
  succeeded: "var(--text-3b8652)",
  partial: "var(--text-a78034)",
  failed: "var(--text-a55143)",
};

// Overview shows how server backups are doing: totals, the last 30 days of
// runs and bytes added, what needs attention and recent runs, each leading
// to its details.
export default function Overview({
  onPolicies,
  onSnapshots,
  onRepositories,
}: {
  onPolicies: () => void;
  onSnapshots: (policy: string) => void;
  onRepositories: () => void;
}) {
  const [d, setD] = useState<Dashboard | null>(null),
    [tests, setTests] = useState<RestoreTest[]>([]),
    [job, setJob] = useState(""),
    [error, setError] = useState("");
  useEffect(() => {
    void api<Dashboard>("/backup-dashboard")
      .then(setD)
      .catch((e) => setError(message(e)));
    void api<RestoreTest[]>("/backup-restore-tests?limit=5")
      .then(setTests)
      .catch(() => {});
  }, []);
  if (!d) return <ErrorBox error={error} />;
  if (d.policies === 0 && d.snapshots === 0)
    return (
      <Empty title="No server backups yet">
        Add a repository and a backup policy; their runs and snapshots show
        here.
      </Empty>
    );
  const days = d.trend.length;
  const most = Math.max(
    1,
    ...d.trend.map((t) => t.succeeded + t.partial + t.failed),
  );
  const mostBytes = Math.max(1, ...d.trend.map((t) => t.bytesAdded));
  const totals = d.trend.reduce(
    (a, t) => ({
      succeeded: a.succeeded + t.succeeded,
      partial: a.partial + t.partial,
      failed: a.failed + t.failed,
      bytes: a.bytes + t.bytesAdded,
    }),
    { succeeded: 0, partial: 0, failed: 0, bytes: 0 },
  );
  return (
    <>
      <ErrorBox error={error} />
      <section className="backup-stats" aria-label="Backup totals">
        <button className="stat" onClick={onPolicies}>
          <strong>
            {d.enabledPolicies}
            {d.enabledPolicies !== d.policies && <small>/{d.policies}</small>}
          </strong>
          <span>Policies enabled</span>
        </button>
        <div className="stat">
          <strong>{d.servers}</strong>
          <span>Servers backed up</span>
        </div>
        <button className="stat" onClick={onRepositories}>
          <strong>{d.repositories}</strong>
          <span>Repositories</span>
        </button>
        <button className="stat" onClick={() => onSnapshots("")}>
          <strong>{d.snapshots.toLocaleString()}</strong>
          <span>Snapshots</span>
        </button>
        <div className="stat">
          <strong>{d.measured ? size(d.storedBytes) : "—"}</strong>
          <span>
            Stored
            {d.measured < d.repositories &&
              ` (${d.measured} of ${d.repositories} measured)`}
          </span>
        </div>
      </section>

      {d.attention.length > 0 && (
        <section aria-label="Needs attention">
          <h3>Needs attention</h3>
          <ul className="plain-list">
            {d.attention.map((a) => (
              <li key={a.policyId}>
                <button className="text-button" onClick={onPolicies}>
                  <strong>{a.policyName}</strong>
                </button>{" "}
                <small className="muted">on {a.server}</small> · {a.reason}
              </li>
            ))}
          </ul>
        </section>
      )}

      <section aria-label="Last 30 days">
        <h3>Last 30 days</h3>
        <p className="muted">
          {totals.succeeded} succeeded · {totals.partial} partial ·{" "}
          {totals.failed} failed · {size(totals.bytes)} added
        </p>
        <svg
          className="backup-trend"
          viewBox={`0 0 ${days * 10} 60`}
          preserveAspectRatio="none"
          role="img"
          aria-label={`Runs per day over the last ${days} days`}
        >
          {d.trend.map((t, i) => {
            let y = 60;
            return (["failed", "partial", "succeeded"] as const).map((k) => {
              const h = (t[k] / most) * 56;
              y -= h;
              return h > 0 ? (
                <rect
                  key={t.day + k}
                  x={i * 10 + 1}
                  y={y}
                  width={8}
                  height={h}
                  fill={colors[k]}
                >
                  <title>{`${t.day}: ${t[k]} ${k}`}</title>
                </rect>
              ) : null;
            });
          })}
        </svg>
        <svg
          className="backup-trend"
          viewBox={`0 0 ${days * 10} 30`}
          preserveAspectRatio="none"
          role="img"
          aria-label={`Bytes added per day over the last ${days} days`}
        >
          {d.trend.map((t, i) => {
            const h = (t.bytesAdded / mostBytes) * 28;
            return h > 0 ? (
              <rect
                key={t.day}
                x={i * 10 + 1}
                y={30 - h}
                width={8}
                height={h}
                fill="var(--muted)"
              >
                <title>{`${t.day}: ${size(t.bytesAdded)} added`}</title>
              </rect>
            ) : null;
          })}
        </svg>
        <div className="trend-axis">
          <small>{d.trend[0]?.day}</small>
          <small>{d.trend[days - 1]?.day}</small>
        </div>
      </section>

      <section aria-label="Restore tests">
        <h3>Restore tests</h3>
        {tests.length === 0 ? (
          <p className="muted">
            No restore tests yet. Test a snapshot from Snapshots, or add the
            step "Test restoring a backup policy's latest snapshot" to a
            scheduled Procedure.
          </p>
        ) : (
          <ul className="plain-list">
            {tests.map((t) => (
              <li key={t.id}>
                <Badge
                  tone={
                    t.status === "passed"
                      ? "good"
                      : t.status === "failed"
                        ? "bad"
                        : "neutral"
                  }
                >
                  {t.status}
                </Badge>{" "}
                <span className="mono">{t.snapshot.slice(0, 8)}</span>{" "}
                {t.policy || t.repository} on {t.server} ·{" "}
                {t.status === "passed"
                  ? `${t.verified} files (${size(t.verifiedBytes)}) read back`
                  : t.error}{" "}
                {t.evidence && (
                  <small>
                    recovered in {t.evidence.totalSeconds.toFixed(1)}s
                    {t.checks.length > 0 &&
                      `, ${t.checks.filter((c) => c.status === "passed").length} of ${t.checks.length} checks passed`}
                  </small>
                )}{" "}
                <small className="muted">
                  {new Date(t.startedAt).toLocaleString()}
                </small>{" "}
                <a
                  className="text-button"
                  href={`/api/backup-restore-tests/${t.id}/evidence`}
                  download
                >
                  Evidence
                </a>{" "}
                {t.jobId && (
                  <button
                    className="text-button"
                    onClick={() => setJob(t.jobId)}
                  >
                    Output
                  </button>
                )}
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-label="Recent runs">
        <h3>Recent runs</h3>
        {d.recent.length === 0 ? (
          <p className="muted">No runs yet.</p>
        ) : (
          <div className="table-wrap">
            <table aria-label="Recent backup runs">
              <thead>
                <tr>
                  <th>STARTED</th>
                  <th>POLICY</th>
                  <th>STATUS</th>
                  <th>ADDED</th>
                  <th>ACTIONS</th>
                </tr>
              </thead>
              <tbody>
                {d.recent.map((r) => (
                  <tr key={r.id}>
                    <td>
                      {new Date(r.startedAt).toLocaleString()}
                      <small>{r.trigger}</small>
                    </td>
                    <td>
                      <button
                        className="text-button"
                        title="Show this policy's snapshots"
                        onClick={() => onSnapshots(r.policyId)}
                      >
                        {r.policyName}
                      </button>
                      <small>{r.server}</small>
                    </td>
                    <td>
                      <Badge tone={tones[r.status] ?? "neutral"}>
                        {r.status}
                      </Badge>
                      {r.error && <small>{r.error}</small>}
                    </td>
                    <td>{size(r.bytesAdded)}</td>
                    <td>
                      {r.jobId && (
                        <button onClick={() => setJob(r.jobId)}>Output</button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}
