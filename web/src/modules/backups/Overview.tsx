import { LoadingPlaceholder } from "../../components/Skeleton";
import { useCallback, useEffect, useState } from "react";
import { ErrorSummary } from "../../components/ErrorSummary";
import { api, message } from "../../lib/api";
import {
  Ago,
  MetricStrip,
  Panel,
  Status,
  type Tone,
} from "../../components/workspace";
import { useLive } from "../../lib/live";
import { JobDialog } from "../jobs/Executions";
import { size } from "./format";
import { RunTimeline, type RunMark } from "./layout/RunTimeline";
import { CapacityMeter, type RepositoryUse } from "./layout/CapacityMeter";
import { HealthSummary, backupHealth } from "./layout/HealthSummary";
import { HelpTip } from "../../components/HelpTip";
import SetupChecklist, { NotSetUp } from "../../components/SetupChecklist";
import { backupSteps } from "../../lib/setupsteps";
import { seconds, type Explanation } from "../../lib/errorSummary";
import { AIHelpButton, AIHelperButton } from "../ai/assistant/AIHelp";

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
    explained?: Explanation;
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
    status?: string;
    error?: string;
    explained?: Explanation;
    recoverable?: { time: string; repository: string };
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
  explained?: Explanation;
  startedAt: string;
  checks: { name: string; status: string }[];
  evidence: { totalSeconds: number; manifestDigest: string } | null;
};

type Copy = {
  repositoryId: string;
  repository: string;
  kind: string;
  immutability?: string;
  latest?: string;
  snapshots: number;
  verifyStatus?: string;
  verifiedAt?: string;
};
type PolicyPoints = {
  id: string;
  name: string;
  server: string;
  enabled: boolean;
  schedule: string;
  nextRun?: string;
  lastStatus?: string;
  lastRunAt?: string;
  lastError?: string;
  copies: Copy[];
  tested?: string;
  testStatus?: string;
  runs: RunMark[];
};

const runTone: Record<string, Tone> = {
  succeeded: "good",
  partial: "warn",
  failed: "bad",
  interrupted: "bad",
  running: "neutral",
};
const day = 86400000;
type Source = "dashboard" | "points" | "tests" | "repositories";

// A copy is fresh when its newest snapshot is under two days old, the
// same rule the attention list uses.
export function copyState(c: Copy, now = Date.now()): [Tone, string] {
  if (!c.latest) return ["bad", "No recovery point yet"];
  const age = now - new Date(c.latest).getTime();
  return age < 2 * day ? ["good", "Fresh"] : ["warn", "Older than 2 days"];
}
function verifyState(c: Copy): [Tone, string] {
  if (!c.verifyStatus) return ["unknown", "Integrity never checked"];
  if (c.verifyStatus === "ok") return ["good", "Integrity checked"];
  return ["bad", c.verifyStatus === "damaged" ? "Damaged" : "Check failed"];
}

// Overview shows what can be recovered and how fresh each copy is, then
// what needs attention, the last 30 days and recent runs.
// overdue: a scheduled run more than two minutes late.
const overdue = (at: string) => new Date(at).getTime() < Date.now() - 120_000;

export default function Overview({
  onPolicies,
  onSnapshots,
  onRepositories,
  server,
  onClearServer,
}: {
  server?: string;
  onClearServer?: () => void;
  onPolicies: () => void;
  onSnapshots: (policy: string) => void;
  onRepositories: () => void;
}) {
  const [d, setD] = useState<Dashboard | null>(null),
    [points, setPoints] = useState<PolicyPoints[] | null>(null),
    [tests, setTests] = useState<RestoreTest[]>([]),
    [repos, setRepos] = useState<RepositoryUse[] | null>(null),
    [job, setJob] = useState(""),
    // Each source fails on its own, so one failure never reads as another
    // source being empty.
    [errors, setErrors] = useState<Partial<Record<Source, string>>>({});
  const failed = (source: Source) => (e: unknown) =>
    setErrors((all) => ({ ...all, [source]: message(e) }));
  const load = useCallback(() => {
    setErrors({});
    void api<Dashboard>("/backup-dashboard")
      .then(setD)
      .catch(failed("dashboard"));
    void api<{ policies: PolicyPoints[] }>("/backup-recovery-points")
      .then((r) =>
        setPoints(
          server ? r.policies.filter((p) => p.server === server) : r.policies,
        ),
      )
      .catch(failed("points"));
    void api<RestoreTest[]>("/backup-restore-tests?limit=5")
      .then(setTests)
      .catch(failed("tests"));
    void api<RepositoryUse[]>("/backup-repositories")
      .then(setRepos)
      .catch(failed("repositories"));
  }, [server]);
  useEffect(load, [load]);
  // Recovery's part of the setup; a product without Recovery has neither.
  const [recovery, setRecovery] = useState<{
    objectives: boolean | null;
    drilled: boolean | null;
  } | null>(null);
  useEffect(() => {
    let live = true;
    void Promise.all([
      api<{
        counts: { services: number; excluded: number; rpoNotSet: number };
      }>("/recovery/overview")
        .then(
          ({ counts: c }) =>
            c.services > 0 && c.rpoNotSet < c.services - c.excluded,
        )
        .catch(() => null),
      api<{ runs: unknown[] }>("/recovery/runs?kind=drill&limit=1")
        .then((r) => r.runs.length > 0)
        .catch(() => null),
    ]).then(
      ([objectives, drilled]) => live && setRecovery({ objectives, drilled }),
    );
    return () => {
      live = false;
    };
  }, []);
  // The four sources share no path segment: follow every backup area.
  useLive(["api:/backup-*", ...(job ? [`job:${job}`] : [])], load);
  const retry = (what: string, source: Source) => (
    <div className="bk-unavailable" role="alert">
      <Status tone="unknown">
        Could not load {what}: {errors[source]}
      </Status>
      <button type="button" onClick={load}>
        Retry
      </button>
    </div>
  );
  if (!d)
    return errors.dashboard ? (
      retry("the backup overview", "dashboard")
    ) : (
      <LoadingPlaceholder label="Loading backups…" kind="stats" inset />
    );
  const steps =
    recovery &&
    backupSteps({
      repositories: d.repositories,
      policies: d.policies,
      copied: d.snapshots > 0,
      tested: errors.tests ? null : tests.some((t) => t.status === "passed"),
      ...recovery,
    }).filter(
      (s) =>
        (s.id !== "objective" || recovery.objectives !== null) &&
        (s.id !== "drill" || recovery.drilled !== null),
    );
  if (d.policies === 0 && d.snapshots === 0)
    return (
      <NotSetUp title="No Server Backups Yet" steps={steps ?? []}>
        Backups need a repository and a backup policy.
      </NotSetUp>
    );
  const copies = points?.flatMap((p) => p.copies) ?? [];
  const fresh = copies.filter((c) => copyState(c)[0] === "good").length;
  const verified = copies.filter((c) => c.verifyStatus === "ok").length;
  const days = d.trend.length;
  const firstRun = d.trend.findIndex(
    (t) => t.succeeded + t.partial + t.failed > 0,
  );
  const most = Math.max(
    1,
    ...d.trend.map((t) => t.succeeded + t.partial + t.failed),
  );
  const totals = d.trend.reduce(
    (a, t) => ({
      succeeded: a.succeeded + t.succeeded,
      partial: a.partial + t.partial,
      failed: a.failed + t.failed,
      bytes: a.bytes + t.bytesAdded,
    }),
    { succeeded: 0, partial: 0, failed: 0, bytes: 0 },
  );
  const testedPolicies = points
    ? points.filter(
        (p) =>
          p.testStatus === "passed" &&
          p.tested &&
          Date.now() - new Date(p.tested).getTime() < 30 * day,
      ).length
    : null;
  const failingCount = d.attention.filter((a) =>
    a.reason.startsWith("Last run failed"),
  ).length;
  const late = (points ?? []).filter(
    (p) =>
      p.enabled &&
      p.nextRun &&
      overdue(p.nextRun) &&
      !d.attention.some((a) => a.policyId === p.id),
  );
  return (
    <>
      {server && (
        <p className="notice" role="status">
          Showing recovery points for {server} only.{" "}
          <button type="button" className="text-button" onClick={onClearServer}>
            Show Every Server
          </button>
        </p>
      )}
      {!server && (
        <SetupChecklist
          id="backups"
          title="Backup and Recovery Setup"
          steps={steps}
          hideWhenDone
        />
      )}
      {points && (
        <HealthSummary
          {...backupHealth({
            failing: failingCount,
            attention: d.attention.length + late.length,
            stale: copies.filter((c) => c.latest).length - fresh,
            missing: copies.filter((c) => !c.latest).length,
            copies: copies.length,
            unchecked: copies.length - verified,
          })}
        >
          {d.enabledPolicies} of {d.policies} polic
          {d.policies === 1 ? "y" : "ies"} enabled on {d.servers} Server
          {d.servers === 1 ? "" : "s"}
          {testedPolicies !== null &&
            points &&
            ` · ${testedPolicies} of ${points.length} passed a restore test in 30 days`}
          {d.attention.length + late.length > failingCount &&
            failingCount > 0 &&
            ` · ${d.attention.length + late.length - failingCount} more need${d.attention.length + late.length - failingCount === 1 ? "s" : ""} attention`}
        </HealthSummary>
      )}
      <MetricStrip
        label="Backup totals"
        items={[
          {
            label: "Fresh copies",
            value: points
              ? `${fresh} of ${copies.length}`
              : errors.points
                ? "Unavailable"
                : "…",
            detail: "Newest snapshot under 2 days old, per destination",
          },
          {
            label: "Integrity checked",
            value: points
              ? `${verified} of ${copies.length}`
              : errors.points
                ? "Unavailable"
                : "…",
            detail: "Repository checks; not proof an application restores",
          },
          {
            label: "Restore tested",
            value:
              points && testedPolicies !== null
                ? `${testedPolicies} of ${points.length}`
                : errors.points
                  ? "Unavailable"
                  : "…",
            detail: "Policies whose latest restore test passed in 30 days",
          },
          {
            label: "Stored",
            value: d.measured ? size(d.storedBytes) : "Not measured",
            detail:
              d.measured < d.repositories
                ? `${d.measured} of ${d.repositories} repositories measured`
                : `${d.snapshots.toLocaleString()} snapshots in ${d.repositories} repositories`,
          },
        ]}
      />
      {d.attention.length + late.length > 0 && (
        <Panel
          title="Needs Attention"
          flush
          meta={`${d.attention.length + late.length}`}
        >
          <ul className="attention-list">
            {late.map((p) => (
              <li key={"late-" + p.id}>
                <span />
                <div>
                  <strong>{p.name}</strong>
                  <span>on {p.server}</span>
                  <small>
                    <Status tone="warn">Scheduled run is overdue</Status>
                    {p.nextRun && <Ago at={p.nextRun} prefix="due " />}
                  </small>
                </div>
                <button type="button" onClick={onPolicies}>
                  Open Policies
                </button>
              </li>
            ))}
            {d.attention.map((a) => (
              <li key={a.policyId}>
                <span />
                <div>
                  <strong>{a.policyName}</strong>
                  <span>on {a.server}</span>
                  <small>
                    <Status
                      tone={
                        a.reason.startsWith("Last run failed") ? "bad" : "warn"
                      }
                    >
                      {a.status ? `Last run ${a.status}` : a.reason}
                    </Status>
                    {a.lastRun && <Ago at={a.lastRun} prefix="last run " />}
                    {a.recoverable ? (
                      <Ago
                        at={a.recoverable.time}
                        prefix={`can restore from ${a.recoverable.repository}, `}
                      />
                    ) : (
                      "No snapshot to restore from"
                    )}
                  </small>
                  <ErrorSummary
                    text={a.error}
                    explained={a.explained}
                    serverName={a.server}
                  />
                </div>
                {a.reason.startsWith("Last run failed") && (
                  <AIHelpButton
                    kind="error"
                    node="backup-recovery/backups"
                    title={a.policyName}
                    item={{
                      kind: "backup-policy",
                      id: a.policyId,
                      name: a.policyName,
                    }}
                    error={a.reason}
                    details={{ Policy: a.policyName, Server: a.server }}
                  />
                )}
                <button type="button" onClick={onPolicies}>
                  Open Policies
                </button>
              </li>
            ))}
          </ul>
        </Panel>
      )}
      <Panel
        title="Policies"
        className="bk-policies"
        flush
        meta={
          <HelpTip as="span" doc="backups">
            Run history, then each destination as a separate copy with its own
            freshness
          </HelpTip>
        }
        action={
          <button type="button" onClick={onRepositories}>
            Repositories
          </button>
        }
      >
        {errors.points ? (
          retry("policies", "points")
        ) : !points ? (
          <LoadingPlaceholder label="Loading policies…" inset />
        ) : (
          <div className="table-scroll" tabIndex={0} aria-label="Policies">
            <table>
              <thead>
                <tr>
                  <th scope="col">Policy</th>
                  <th scope="col">Runs</th>
                  <th scope="col">Copies</th>
                  <th scope="col">Next run</th>
                  <th scope="col">Restore test</th>
                </tr>
              </thead>
              <tbody>
                {points.map((p) => (
                  <tr key={p.id}>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        onClick={() => onSnapshots(p.id)}
                      >
                        {p.name}
                      </button>
                      <small className="row-detail">
                        {p.server}
                        {!p.enabled && " · disabled"}
                      </small>
                    </th>
                    <td className="bk-history">
                      <RunTimeline runs={p.runs ?? []} label={p.name} />
                      {p.lastStatus && p.lastRunAt && (
                        <small className="row-detail">
                          Last {p.lastStatus} <Ago at={p.lastRunAt} />
                        </small>
                      )}
                    </td>
                    <td>
                      <ul className="copy-list">
                        {p.copies.map((c) => {
                          const [tone, text] = copyState(c);
                          const [vTone, vText] = verifyState(c);
                          return (
                            <li key={c.repositoryId}>
                              <strong>{c.repository}</strong>
                              <Status tone={tone}>
                                {c.latest ? (
                                  <>
                                    {text} · <Ago at={c.latest} />
                                  </>
                                ) : (
                                  text
                                )}
                              </Status>
                              <Status tone={vTone}>
                                {vText}
                                {c.verifiedAt && (
                                  <>
                                    {" · "}
                                    <Ago at={c.verifiedAt} />
                                  </>
                                )}
                              </Status>
                              {c.immutability && (
                                <small>{c.immutability}: not pruned</small>
                              )}
                            </li>
                          );
                        })}
                      </ul>
                    </td>
                    <td>
                      {p.nextRun && overdue(p.nextRun) ? (
                        <Status tone="warn">
                          Overdue · due <Ago at={p.nextRun} />
                        </Status>
                      ) : !p.enabled ? (
                        "Disabled"
                      ) : p.nextRun ? (
                        <Ago at={p.nextRun} />
                      ) : p.schedule ? (
                        "Schedule paused"
                      ) : (
                        "Manual and Procedures"
                      )}
                    </td>
                    <td>
                      {p.tested ? (
                        <>
                          <Status
                            tone={
                              p.testStatus === "passed"
                                ? "good"
                                : p.testStatus === "failed"
                                  ? "bad"
                                  : "neutral"
                            }
                          >
                            {p.testStatus || "Running"}
                          </Status>
                          <small className="row-detail">
                            <Ago at={p.tested} />
                          </small>
                        </>
                      ) : (
                        <Status tone="unknown">Never tested</Status>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      <div className="bk-columns">
        <Panel
          title="Repositories"
          flush
          meta={
            d.measured
              ? `${size(d.storedBytes)} stored` +
                (d.measured < d.repositories
                  ? `, ${d.measured} of ${d.repositories} measured`
                  : "")
              : "Not measured"
          }
          action={
            <button type="button" onClick={onRepositories}>
              Manage
            </button>
          }
        >
          {errors.repositories ? (
            retry("repositories", "repositories")
          ) : !repos ? (
            <LoadingPlaceholder label="Loading repositories…" inset />
          ) : repos.length === 0 ? (
            <p className="panel-note">No repositories yet.</p>
          ) : (
            <CapacityMeter repositories={repos} onOpen={onRepositories} />
          )}
        </Panel>
        <Panel title="Last 30 Days" meta={`${size(totals.bytes)} added`}>
          <p className="panel-text">
            {totals.succeeded} succeeded · {totals.partial} partial ·{" "}
            {totals.failed} failed
          </p>
          <svg
            className="backup-trend"
            viewBox={`0 0 ${days * 10} 60`}
            preserveAspectRatio="none"
            role="img"
            aria-label={`Runs per day over the last ${days} days: ${totals.succeeded} succeeded, ${totals.partial} partial, ${totals.failed} failed`}
          >
            {[4, 32].map((y) => (
              <line
                key={y}
                x1={0}
                x2={days * 10}
                y1={y}
                y2={y}
                className="bk-gridline"
              />
            ))}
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
                    className={"trend-" + k}
                  >
                    <title>{`${t.day}: ${t[k]} ${k}`}</title>
                  </rect>
                ) : null;
              });
            })}
          </svg>
          <div className="trend-axis">
            <small>{d.trend[0]?.day}</small>
            <small>{d.trend[days - 1]?.day}</small>
          </div>
          <p className="bk-scale">
            Top line: {most} run{most === 1 ? "" : "s"} a day; middle line:{" "}
            {Math.round(most / 2)}.
            {firstRun > 0 && ` No runs before ${d.trend[firstRun].day}.`}
          </p>
          <ul className="chart-legend">
            <li className="trend-key succeeded">Succeeded (bottom)</li>
            <li className="trend-key partial">Partial</li>
            <li className="trend-key failed">Failed (top)</li>
          </ul>
        </Panel>
      </div>
      <Panel
        title="Restore Tests"
        flush
        action={
          <div className="ai-helpers">
            <AIHelperButton
              helper="backup_digest"
              node="backup-recovery/backups"
            />
            <AIHelperButton
              helper="restore_reminders"
              node="backup-recovery/recovery"
            />
          </div>
        }
      >
        {errors.tests ? (
          retry("restore tests", "tests")
        ) : tests.length === 0 ? (
          <p className="panel-note">
            No restore tests yet.{" "}
            <HelpTip as="span" doc="backups">
              Test a snapshot from Snapshots, or add the step &quot;Test
              restoring a backup policy&apos;s latest snapshot&quot; to a
              scheduled Procedure.
            </HelpTip>
          </p>
        ) : (
          <ul className="attention-list">
            {tests.map((t) => (
              <li key={t.id}>
                <span />
                <div>
                  <strong>{t.policy || t.repository}</strong>
                  <span>
                    {t.status === "passed"
                      ? `${t.verified} files (${size(t.verifiedBytes)}) read back on ${t.server}`
                      : `on ${t.server}`}
                    {t.evidence &&
                      ` · recovered in ${seconds(t.evidence.totalSeconds)}` +
                        (t.checks.length
                          ? `, ${t.checks.filter((c) => c.status === "passed").length} of ${t.checks.length} checks passed`
                          : "")}
                  </span>
                  {t.status !== "passed" && (
                    <ErrorSummary
                      text={t.error}
                      explained={t.explained}
                      serverName={t.server}
                    />
                  )}
                  <small>
                    <Status
                      tone={
                        t.status === "passed"
                          ? "good"
                          : t.status === "failed"
                            ? "bad"
                            : "neutral"
                      }
                    >
                      {t.status}
                    </Status>
                    <Ago at={t.startedAt} />
                    <a
                      className="button"
                      href={`/api/backup-restore-tests/${t.id}/evidence`}
                      download
                    >
                      Evidence
                    </a>
                    {t.jobId && (
                      <button type="button" onClick={() => setJob(t.jobId)}>
                        Output
                      </button>
                    )}
                  </small>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Panel>
      <Panel title="Recent Runs" flush>
        {d.recent.length === 0 ? (
          <p className="panel-note">No runs yet.</p>
        ) : (
          <div
            className="table-scroll"
            tabIndex={0}
            aria-label="Recent backup runs"
          >
            <table aria-label="Recent backup runs">
              <thead>
                <tr>
                  <th scope="col">Started</th>
                  <th scope="col">Policy</th>
                  <th scope="col">Status</th>
                  <th scope="col">Added</th>
                  <th scope="col">Output</th>
                </tr>
              </thead>
              <tbody>
                {d.recent.map((r) => (
                  <tr key={r.id}>
                    <td>
                      <Ago at={r.startedAt} />
                      <small className="row-detail">{r.trigger}</small>
                    </td>
                    <th scope="row">
                      <button
                        type="button"
                        className="row-link"
                        title="Show this policy's snapshots"
                        onClick={() => onSnapshots(r.policyId)}
                      >
                        {r.policyName}
                      </button>
                      <small className="row-detail">{r.server}</small>
                    </th>
                    <td>
                      <Status tone={runTone[r.status] ?? "neutral"}>
                        {r.status}
                      </Status>
                      <ErrorSummary
                        text={r.error}
                        explained={r.explained}
                        serverName={r.server}
                      />
                    </td>
                    <td>{size(r.bytesAdded)}</td>
                    <td>
                      {r.jobId && (
                        <button type="button" onClick={() => setJob(r.jobId)}>
                          Output
                        </button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {job && <JobDialog id={job} onClose={() => setJob("")} />}
    </>
  );
}
