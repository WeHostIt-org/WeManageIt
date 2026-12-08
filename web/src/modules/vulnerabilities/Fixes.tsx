import { useEffect, useState } from "react";
import { FlaskConical, ListChecks, RefreshCw, Send } from "lucide-react";
import { api, message } from "../../lib/api";
import { useLive } from "../../lib/live";
import { Badge, ErrorBox, Field, TableWrap } from "../../components/ui";
import { MetricStrip, Status, type Tone } from "../../components/workspace";
import type { Job } from "../jobs/Executions";
import { bucketTone, day, short, type Plan, type Policy } from "./shared";
import { HelpTip } from "../../components/HelpTip";

// What an update does for a finding, and the update itself, as
// GET /vulnerabilities/findings/{id}/fixes answers.
export type Verdict = {
  findingId: string;
  advisory: string;
  package: string;
  verdict: "clears" | "likely" | "still-affected" | "unknown";
  evidence: string;
};
export type Candidate = {
  id: string;
  subjectKind: string;
  environment: string;
  source: string;
  current: string;
  candidate: string;
  state: string;
  error: string;
  risk: "low" | "medium" | "high";
  checkedAt: string | null;
  clears: number;
  stillAffected: number;
  detail: {
    reference?: string;
    change?: string;
    digest?: string;
    removed?: boolean;
    stale?: boolean;
    introduces?: {
      advisory: string;
      package: string;
      severity: string;
      kev: boolean;
    }[];
    app?: {
      label: string;
      current: string;
      version: string;
      url: string;
      security: boolean;
    } | null;
    plugin?: { name: string; current: string; version: string } | null;
    packages?: {
      name: string;
      from: string;
      to: string;
      repository: string;
      security: boolean;
    }[];
    notes?: string[];
  };
  verdicts: Verdict[];
};
export type FixInfo = {
  findingId: string;
  state: string;
  fixed: string;
  checkedAt: string | null;
  recheckAt: string | null;
  candidates: Candidate[];
  suggestions: { kind: string; detail: string }[];
};

export const fixStates: Record<string, [string, Tone]> = {
  available: ["Fix available", "good"],
  likely: ["Probably fixed by an update", "warn"],
  "update-insufficient": ["Updates do not fix it", "warn"],
  "no-fix": ["No fix exists", "bad"],
  "no-candidate": ["No update provides the fix", "warn"],
  unchecked: ["Not checked for fixes", "unknown"],
};

const sources: Record<string, string> = {
  "image-digest": "Same tag, rebuilt",
  "image-tag": "Newer tag",
  "app-release": "App release",
  "plugin-version": "Plugin version",
  "os-package": "Server packages",
};

const verdicts: Record<string, [string, Tone]> = {
  clears: ["Clears it", "good"],
  likely: ["Probably clears it", "warn"],
  "still-affected": ["Still has it", "bad"],
  unknown: ["Could not tell", "unknown"],
};

export const riskTone: Record<string, string> = {
  low: "good",
  medium: "warn",
  high: "bad",
};

export function FixState({ state }: { state: string }) {
  const [label, tone] = fixStates[state] ?? fixStates.unchecked;
  return <Status tone={tone}>{label}</Status>;
}

// candidateName says what an update is in words.
function candidateName(c: Candidate) {
  const d = c.detail;
  if (d.app) return `${d.app.label} ${d.app.version}`;
  if (d.plugin) return `${d.plugin.name} plugin ${d.plugin.version}`;
  if (c.source === "os-package") return `Packages on ${c.environment}`;
  return d.reference || c.candidate;
}

// FindingFixes is a finding's Fixes section: whether an update fixes it,
// every update checked with its verdict and evidence, and what limits the
// risk when none does.
export function FindingFixes({
  id,
  advisory,
  operator,
  onJob,
}: {
  id: string;
  advisory: string;
  operator: boolean;
  onJob: (id: string) => void;
}) {
  const [info, setInfo] = useState<FixInfo | null>(null),
    [error, setError] = useState(""),
    [planned, setPlanned] = useState(""),
    [busy, setBusy] = useState(false);
  async function load() {
    try {
      setInfo(await api<FixInfo>(`/vulnerabilities/findings/${id}/fixes`));
      setError("");
    } catch (e) {
      setError(message(e));
    }
  }
  useEffect(() => {
    void load();
  }, [id]);
  // Checking for fixes runs in the background and updates the findings.
  useLive(["api:/vulnerabilities/findings"], load);
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  if (!info) return <ErrorBox error={error} />;
  const clears = info.candidates.some((c) =>
    c.verdicts.some((v) => v.findingId === id && v.verdict === "clears"),
  );
  return (
    <section className="finding-fixes" aria-labelledby={`fixes-${id}`}>
      <div className="fixes-head">
        <h4 id={`fixes-${id}`}>Fixes</h4>
        <FixState state={info.state} />
        {info.checkedAt && (
          <small className="muted">checked {day(info.checkedAt)}</small>
        )}
        {operator && (
          <div className="button-row">
            <button
              disabled={busy}
              onClick={() =>
                void act(async () => {
                  const j = await api<Job>(
                    "/vulnerabilities/candidates/check",
                    "POST",
                    { findingId: id },
                  );
                  onJob(j.id);
                })
              }
            >
              <RefreshCw size={16} aria-hidden="true" />
              Check for Fixes
            </button>
            {clears && (
              <button
                className="primary"
                disabled={busy}
                onClick={() =>
                  void act(async () => {
                    const p = await api<Plan>(
                      "/vulnerabilities/plans",
                      "POST",
                      {
                        name: "Fix " + advisory,
                        filter: { findings: [id] },
                      },
                    );
                    setPlanned(p.name);
                  })
                }
              >
                <ListChecks size={16} aria-hidden="true" />
                Plan This Fix
              </button>
            )}
          </div>
        )}
      </div>
      <ErrorBox error={error} />
      {planned && (
        <p className="notice" role="status">
          {planned} is a draft plan on the Remediation tab, ready for review.
        </p>
      )}
      {info.state === "unchecked" && info.candidates.length === 0 && (
        <p className="muted">
          Nothing has been checked yet.{" "}
          <HelpTip as="span" doc="vulnerabilities">
            A check finds newer images or packages and scans them before
            anything is offered.
          </HelpTip>
        </p>
      )}
      {info.candidates.length > 0 && (
        <TableWrap>
          <table className="fix-candidates" aria-label="Updates checked">
            <thead>
              <tr>
                <th>UPDATE</th>
                <th>FOR THIS FINDING</th>
                <th>RISK</th>
              </tr>
            </thead>
            <tbody>
              {info.candidates.map((c) => {
                const v = c.verdicts.find((x) => x.findingId === id);
                const [label, tone] = verdicts[v?.verdict ?? "unknown"];
                return (
                  <tr key={c.id}>
                    <th scope="row">
                      <span className={c.detail.reference ? "mono" : ""}>
                        {candidateName(c)}
                      </span>
                      <small className="muted">
                        {sources[c.source] ?? c.source}
                        {c.detail.change &&
                          c.detail.change !== "app" &&
                          c.detail.change !== "plugin" &&
                          ` · ${c.detail.change}`}
                        {c.environment && ` · ${c.environment}`}
                        {c.detail.digest && ` · ${short(c.detail.digest)}`}
                        {c.clears > 0 && ` · clears ${c.clears}`}
                      </small>
                      {c.detail.app?.url && (
                        <small>
                          <a
                            href={c.detail.app.url}
                            target="_blank"
                            rel="noreferrer"
                          >
                            Release notes
                          </a>
                        </small>
                      )}
                    </th>
                    <td>
                      <Status tone={tone}>{label}</Status>
                      {v && <small className="muted">{v.evidence}</small>}
                      {c.error && <small className="muted">{c.error}</small>}
                      {(c.detail.introduces?.length ?? 0) > 0 && (
                        <small className="fix-adds">
                          Adds {c.detail.introduces!.length}:{" "}
                          {c.detail
                            .introduces!.slice(0, 3)
                            .map(
                              (n) =>
                                `${n.advisory} (${n.severity.toLowerCase()}${n.kev ? ", exploited" : ""})`,
                            )
                            .join(", ")}
                        </small>
                      )}
                    </td>
                    <td>
                      <Badge tone={riskTone[c.risk]}>{c.risk}</Badge>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </TableWrap>
      )}
      {info.suggestions.length > 0 && (
        <>
          <h5>Until it is fixed</h5>
          <ul className="fix-suggestions">
            {info.suggestions.map((s, i) => (
              <li key={i}>{s.detail}</li>
            ))}
          </ul>
        </>
      )}
      {info.recheckAt && (
        <p className="muted">Looked at again on {day(info.recheckAt)}.</p>
      )}
    </section>
  );
}

const minutes = (seconds: number) =>
  seconds < 60 ? `${seconds} s` : `${Math.round(seconds / 60)} min`;

// PlanSummary says what a plan clears, probably clears and leaves, with
// its risk and estimated downtime.
export function PlanSummary({ plan }: { plan: Plan }) {
  const s = plan.summary;
  if (!s || plan.version < 2) return null;
  return (
    <div className="plan-summary">
      <MetricStrip
        label="What the plan does"
        items={[
          {
            label: "Clears",
            value: s.clears.length,
            detail: "checked updates",
          },
          {
            label: "Probably clears",
            value: s.likely.length,
            detail: "not checked",
          },
          { label: "Remain", value: s.remains.length },
          { label: "Risk", value: s.risk },
          {
            label: "Downtime",
            value: minutes(s.downtime.seconds),
            detail: `longest ${minutes(s.downtime.longest)}`,
          },
        ]}
      />
      <small className="muted">{s.downtime.basis}.</small>
      {s.remains.length > 0 && (
        <details className="plan-remains">
          <summary>{s.remains.length} findings remain, and why</summary>
          <ul className="plain-list">
            {s.remains.map((r) => (
              <li key={r.id}>
                <Badge tone={bucketTone[r.bucket]}>{r.bucket}</Badge>{" "}
                <span className="mono">{r.advisory}</span> {r.package} in{" "}
                {r.target}
                <small className="muted">{r.reason}</small>
              </li>
            ))}
          </ul>
        </details>
      )}
    </div>
  );
}

const changeLabels: Record<string, string> = {
  container: "Container",
  "stack-pull": "Stack",
  stack: "Compose file",
  git: "Merge request",
  app: "App update",
  plugin: "Plugin update",
  manual: "By hand",
};

// StepDetail lists what a step changes on each server, and the packages it
// installs.
export function StepDetail({ item }: { item: Plan["items"][number] }) {
  return (
    <>
      {item.changes && item.changes.length > 0 && (
        <ul className="plain-list step-changes" aria-label="Changes">
          {item.changes.map((c, i) => (
            <li key={i}>
              <Badge tone={c.kind === "manual" ? "warn" : "neutral"}>
                {changeLabels[c.kind] ?? c.kind}
              </Badge>{" "}
              {c.detail}
            </li>
          ))}
        </ul>
      )}
      {item.packages && item.packages.length > 0 && (
        <TableWrap>
          <table className="fix-candidates" aria-label="Packages">
            <thead>
              <tr>
                <th>PACKAGE</th>
                <th>FROM</th>
                <th>TO</th>
              </tr>
            </thead>
            <tbody>
              {item.packages.map((p) => (
                <tr key={p.name}>
                  <th scope="row">
                    {p.name}
                    {p.repository && (
                      <small className="muted">{p.repository}</small>
                    )}
                  </th>
                  <td className="mono">{p.from}</td>
                  <td className="mono">{p.to}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableWrap>
      )}
    </>
  );
}

// PlanReview runs a plan's dry run and shows it, and asks for approval
// when the policy approves plans in Approvals.
export function PlanReview({
  plan,
  policy,
  operator,
  onJob,
  onChanged,
}: {
  plan: Plan;
  policy: Policy;
  operator: boolean;
  onJob: (id: string) => void;
  onChanged: () => void;
}) {
  const [error, setError] = useState(""),
    [busy, setBusy] = useState(false);
  const d = plan.dryRun;
  const approvals = policy.patching?.approval?.mode === "approvals";
  async function act(fn: () => Promise<void>) {
    setBusy(true);
    try {
      await fn();
      setError("");
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="plan-review">
      <ErrorBox error={error} />
      {plan.auto && (
        <p className="notice" role="note">
          Approved by the automatic rule <strong>{plan.auto}</strong> in the
          policy, and scheduled for the next maintenance window.
        </p>
      )}
      {plan.status === "pending" && (
        <p className="notice" role="status">
          Waiting for an administrator in Approvals.
        </p>
      )}
      {plan.status === "rejected" && (
        <p className="notice" role="note">
          Rejected by {plan.reviewedBy}
          {plan.reviewNote && `: ${plan.reviewNote}`}.
        </p>
      )}
      {plan.status === "stale" && (
        <p className="notice" role="note">
          Out of date: make the plan again.
        </p>
      )}
      {operator && (
        <div className="button-row">
          <button
            disabled={busy}
            onClick={() =>
              void act(async () => {
                const j = await api<Job>(
                  `/vulnerabilities/plans/${plan.id}/dry-run`,
                  "POST",
                );
                onJob(j.id);
              })
            }
          >
            <FlaskConical size={16} aria-hidden="true" />
            Dry Run
          </button>
          {approvals &&
            (plan.status === "draft" || plan.status === "rejected") && (
              <button
                disabled={busy}
                onClick={() =>
                  void act(async () => {
                    await api(
                      `/vulnerabilities/plans/${plan.id}/approval`,
                      "POST",
                    );
                    onChanged();
                  })
                }
              >
                <Send size={16} aria-hidden="true" />
                Request Approval
              </button>
            )}
        </div>
      )}
      {d ? (
        <details className="dry-run" open={!d.ok}>
          <summary>
            <Status tone={d.ok ? "good" : "warn"}>
              {d.ok ? "Dry run passed" : "The dry run found problems"}
            </Status>{" "}
            <small className="muted">{day(d.at)}</small>
          </summary>
          <ol className="plain-list">
            {d.steps.map((s, i) => (
              <li key={i}>
                <strong>
                  Step {s.index + 1}
                  {s.environment && ` on ${s.environment}`}
                </strong>{" "}
                <Status tone={s.ok ? "good" : "warn"}>
                  {s.ok ? "Would run" : "Would not run as planned"}
                </Status>
                <ul className="dry-checks">
                  {s.checks.map((c, j) => (
                    <li key={j}>
                      <Status
                        tone={
                          !c.ok
                            ? "bad"
                            : c.detail.startsWith("Warns:")
                              ? "warn"
                              : c.name === "Excluded"
                                ? "neutral"
                                : "good"
                        }
                      >
                        {c.name}
                      </Status>{" "}
                      <span className="muted">{c.detail}</span>
                    </li>
                  ))}
                </ul>
                {s.changes.length > 0 && (
                  <pre className="log-output">{s.changes.join("\n")}</pre>
                )}
                {s.restarts.length > 0 && (
                  <p className="muted">
                    Would restart {s.restarts.join(", ")}.
                  </p>
                )}
                {s.reboot && <p className="muted">Needs a Server restart.</p>}
                {s.simulation && (
                  <details>
                    <summary>Package Manager Simulation</summary>
                    <pre className="log-output">{s.simulation}</pre>
                  </details>
                )}
              </li>
            ))}
          </ol>
        </details>
      ) : (
        <p className="muted">
          No dry run yet. It checks every step and changes nothing.
        </p>
      )}
    </div>
  );
}

const ruleSources = [
  "image-digest",
  "image-tag",
  "app-release",
  "plugin-version",
  "os-package",
];

// PatchingPolicy edits how fixes are looked for, how plans are approved,
// and the rules that approve some automatically.
export function PatchingPolicy({
  policy,
  setPolicy,
  admin,
}: {
  policy: Policy;
  setPolicy: (p: Policy) => void;
  admin: boolean;
}) {
  const p = policy.patching;
  if (!p) return null;
  const set = (change: Partial<NonNullable<Policy["patching"]>>) =>
    setPolicy({ ...policy, patching: { ...p, ...change } });
  const setApproval = (
    change: Partial<NonNullable<Policy["patching"]>["approval"]>,
  ) => set({ approval: { ...p.approval, ...change } });
  return (
    <>
      <h4>Patching</h4>
      <div className="form-grid">
        <label className="check">
          <input
            type="checkbox"
            disabled={!admin}
            checked={p.autoCheck}
            onChange={(e) => set({ autoCheck: e.target.checked })}
          />
          Check for fixes after each scan (pulls candidate images)
        </label>
        <label className="check">
          <input
            type="checkbox"
            disabled={!admin}
            checked={p.keepPulled}
            onChange={(e) => set({ keepPulled: e.target.checked })}
          />
          Keep checked images
        </label>
        <label className="check">
          <input
            type="checkbox"
            disabled={!admin}
            checked={p.refresh}
            onChange={(e) => set({ refresh: e.target.checked })}
          />
          Refresh package lists first
        </label>
        <label className="check">
          <input
            type="checkbox"
            disabled={!admin}
            checked={p.osv}
            onChange={(e) => set({ osv: e.target.checked })}
          />
          Ask OSV where missing fixes are
        </label>
        <Field label="Tags">
          <select
            disabled={!admin}
            value={p.tags}
            onChange={(e) => set({ tags: e.target.value })}
          >
            <option value="patch">Patch releases</option>
            <option value="minor">Minor releases</option>
            <option value="major">Major releases</option>
          </select>
        </Field>
        <Field label="Tags per image">
          <input
            type="number"
            min={1}
            max={5}
            disabled={!admin}
            value={p.maxPerImage}
            onChange={(e) => set({ maxPerImage: Number(e.target.value) })}
          />
        </Field>
        <Field label="Recheck after (days)">
          <input
            type="number"
            min={1}
            max={365}
            disabled={!admin}
            value={p.recheckDays}
            onChange={(e) => set({ recheckDays: Number(e.target.value) })}
          />
        </Field>
        <Field label="Restart the Server">
          <select
            disabled={!admin}
            value={p.reboot}
            onChange={(e) => set({ reboot: e.target.value })}
          >
            <option value="window">Inside a maintenance window</option>
            <option value="always">When the run runs</option>
            <option value="never">Never; I restart it</option>
          </select>
        </Field>
        <Field label="Plans are approved">
          <select
            disabled={!admin}
            value={p.approval.mode}
            onChange={(e) => setApproval({ mode: e.target.value })}
          >
            <option value="review">By an administrator's review</option>
            <option value="approvals">In Approvals</option>
          </select>
        </Field>
        {p.approval.mode === "approvals" && (
          <>
            <Field
              label="Approval groups"
              hint="Comma-separated workspace groups; empty: any administrator"
            >
              <input
                disabled={!admin}
                value={p.approval.groups.join(", ")}
                onChange={(e) =>
                  setApproval({
                    groups: e.target.value
                      .split(",")
                      .map((g) => g.trim())
                      .filter(Boolean),
                  })
                }
              />
            </Field>
            <Field label="Approvals wait (hours)">
              <input
                type="number"
                min={1}
                max={720}
                disabled={!admin}
                value={p.approval.expiresHours}
                onChange={(e) =>
                  setApproval({ expiresHours: Number(e.target.value) })
                }
              />
            </Field>
          </>
        )}
        <label className="check">
          <input
            type="checkbox"
            disabled={!admin}
            checked={p.approval.noSelfApproval}
            onChange={(e) => setApproval({ noSelfApproval: e.target.checked })}
          />
          Four eyes: nobody approves their own plan (in Approvals), or an
          override or Procedure substitutions they set
        </label>
      </div>
      <h4>Automatic Plans</h4>
      <p className="muted">
        A rule approves and schedules plans for the next maintenance window,
        without a person: only updates from the chosen sources, up to the chosen
        risk, never merge requests, and Server restarts only when allowed.
      </p>
      <ul className="plain-list auto-rules" aria-label="Automatic rules">
        {p.auto.map((r, i) => {
          const setRule = (change: Partial<(typeof p.auto)[number]>) =>
            set({
              auto: p.auto.map((x, j) => (j === i ? { ...x, ...change } : x)),
            });
          return (
            <li key={i} className="form-grid">
              <Field label="Rule name">
                <input
                  disabled={!admin}
                  value={r.name}
                  onChange={(e) => setRule({ name: e.target.value })}
                />
              </Field>
              <Field label="Up to risk">
                <select
                  disabled={!admin}
                  value={r.maxRisk}
                  onChange={(e) => setRule({ maxRisk: e.target.value })}
                >
                  <option value="low">Low</option>
                  <option value="medium">Medium</option>
                  <option value="high">High</option>
                </select>
              </Field>
              <fieldset className="rule-sources">
                <legend>Sources</legend>
                {ruleSources.map((s) => (
                  <label key={s} className="check">
                    <input
                      type="checkbox"
                      disabled={!admin}
                      checked={r.sources.includes(s)}
                      onChange={(e) =>
                        setRule({
                          sources: e.target.checked
                            ? [...r.sources, s]
                            : r.sources.filter((x) => x !== s),
                        })
                      }
                    />
                    {sources[s]}
                  </label>
                ))}
              </fieldset>
              <label className="check">
                <input
                  type="checkbox"
                  disabled={!admin}
                  checked={r.reboot}
                  onChange={(e) => setRule({ reboot: e.target.checked })}
                />
                May restart Servers
              </label>
              {admin && (
                <button
                  type="button"
                  onClick={() =>
                    set({ auto: p.auto.filter((_, j) => j !== i) })
                  }
                >
                  Remove Rule
                </button>
              )}
            </li>
          );
        })}
      </ul>
      {admin && (
        <button
          type="button"
          onClick={() =>
            set({
              auto: [
                ...p.auto,
                {
                  name: "Rebuilt tags",
                  sources: ["image-digest"],
                  priorities: [],
                  maxRisk: "low",
                  reboot: false,
                },
              ],
            })
          }
        >
          Add a Rule
        </button>
      )}
    </>
  );
}
