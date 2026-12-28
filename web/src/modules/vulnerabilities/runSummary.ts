// What a remediation run achieved, in words: the verified findings, what
// waits for a restart, on upstream or for a fix to exist, why nothing
// changed, and what waits on a person. Core works out the counts
// (Run.summary); this lays them out.

// RunTarget is an image or Server whose findings have no fixed version.
// step is another step of the run for the same target, under which it is
// shown so it is listed once, or -1; steps are the run's steps it stands
// for.
export type RunTarget = {
  target: string;
  environment: string;
  findings: number;
  step: number;
  steps: number[];
};

export type RunSummary = {
  targeted: number;
  verified: number;
  outcomes: Record<string, number>;
  failed: number;
  manual: number;
  proposed: number;
  needsYou: number;
  // Older Cores send none of these.
  restart?: number;
  interrupted?: number;
  unverified?: number;
  waitingRestart?: number;
  waitingUpstream?: number;
  noFix?: number;
  noFixTargets?: RunTarget[];
};

export type SummaryStep = {
  index?: number;
  action: string;
  status: string;
  target?: string;
  environment?: string;
  findings: { id: string }[] | null;
  resolved: string[];
  remaining: string[];
  pending?: string[];
};

// Run statuses, named for people. A badge always shows its words, so the
// tone is never the only sign.
export const runLabels: Record<string, string> = {
  succeeded: "Done",
  partial: "Partial",
  "no-change": "No Change",
  "needs-you": "Needs You",
  "waiting-upstream": "Waiting on Upstream",
  "no-fix": "No Fix Yet",
  failed: "Failed",
  cancelled: "Cancelled",
  scheduled: "Scheduled",
  queued: "Queued",
  running: "Running",
};

export const runTone: Record<string, string> = {
  succeeded: "good",
  partial: "warn",
  "no-change": "neutral",
  "needs-you": "warn",
  "waiting-upstream": "neutral",
  "no-fix": "neutral",
  failed: "bad",
  cancelled: "neutral",
  scheduled: "neutral",
  queued: "neutral",
  running: "warn",
};

// Step statuses, named for people.
export const stepLabels: Record<string, string> = {
  succeeded: "Verified",
  skipped: "Skipped",
  excluded: "Excluded",
  unchanged: "Unchanged",
  manual: "By Hand",
  stale: "Out of Date",
  proposed: "Merge Request",
  stopped: "Not Run",
  failed: "Failed",
  "rolled-back": "Rolled Back",
  "rollback-failed": "Rollback Failed",
  pending: "Not Started",
  running: "Running",
  interrupted: "Check This Step",
  unverified: "Could Not Verify",
  "restart-needed": "Restart Needed",
  "waiting-upstream": "Waiting on Upstream",
  "no-fix": "No Fix Yet",
};

export const stepTone: Record<string, string> = {
  succeeded: "good",
  skipped: "neutral",
  excluded: "neutral",
  unchanged: "neutral",
  manual: "warn",
  stale: "bad",
  proposed: "good",
  stopped: "neutral",
  failed: "bad",
  "rolled-back": "warn",
  "rollback-failed": "bad",
  pending: "neutral",
  running: "warn",
  interrupted: "warn",
  unverified: "warn",
  "restart-needed": "warn",
  "waiting-upstream": "neutral",
  "no-fix": "neutral",
};

const hostActions = ["upgrade-packages", "install-packages", "kernel-upgrade"];

const plural = (n: number, one: string, many: string) =>
  `${n} ${n === 1 ? one : many}`;

// verifiedLine is the run's headline count.
export function verifiedLine(s: RunSummary) {
  return `${s.verified} of ${s.targeted} Findings Verified`;
}

// waitingCounts is what the run left waiting, apart from the verified
// findings: for a restart, on upstream, with no fix yet. Empty parts are
// left out.
export function waitingCounts(s: RunSummary) {
  const parts: { label: string; count: number }[] = [];
  if (s.waitingRestart)
    parts.push({ label: "Waiting for Restart", count: s.waitingRestart });
  if (s.waitingUpstream)
    parts.push({ label: "Waiting on Upstream", count: s.waitingUpstream });
  if (s.noFix) parts.push({ label: "No Fix Available", count: s.noFix });
  return parts;
}

// noChangeReasons says why a run verified nothing, from its steps: those
// left to a person, merge requests waiting, images or Servers already up
// to date, steps with nothing to run and excluded steps. Empty when the
// run verified something or has not finished.
export function noChangeReasons(status: string, steps: SummaryStep[]) {
  if (status !== "no-change") return "";
  const count = (f: (s: SummaryStep) => boolean) => steps.filter(f).length;
  const manual = count((s) => s.status === "manual"),
    proposed = count((s) => s.status === "proposed"),
    images = count(
      (s) => s.status === "unchanged" && !hostActions.includes(s.action),
    ),
    servers = count(
      (s) => s.status === "unchanged" && hostActions.includes(s.action),
    ),
    skipped = count((s) => s.status === "skipped"),
    excluded = count((s) => s.status === "excluded");
  const parts: string[] = [];
  if (manual)
    parts.push(`${plural(manual, "step was", "steps were")} left to you`);
  if (proposed)
    parts.push(
      `${plural(proposed, "merge request is", "merge requests are")} waiting to be merged`,
    );
  if (images)
    parts.push(
      `${plural(images, "image was", "images were")} already up to date`,
    );
  if (servers)
    parts.push(
      `${plural(servers, "Server already had", "Servers already had")} the newest packages`,
    );
  if (skipped)
    parts.push(`${plural(skipped, "step had", "steps had")} nothing to run`);
  if (excluded)
    parts.push(
      `${plural(excluded, "step was", "steps were")} excluded from the plan`,
    );
  if (!parts.length) return "Nothing changed.";
  return `Nothing changed: ${parts.join(", ")}.`;
}

// needsYouLine names what waits on a person, or is empty.
export function needsYouLine(s: RunSummary) {
  const parts: string[] = [];
  if (s.manual)
    parts.push(plural(s.manual, "step to do by hand", "steps to do by hand"));
  if (s.proposed)
    parts.push(
      plural(s.proposed, "merge request to merge", "merge requests to merge"),
    );
  if (s.restart)
    parts.push(
      plural(
        s.restart,
        "step waits for a Server restart",
        "steps wait for a Server restart",
      ),
    );
  if (s.interrupted)
    parts.push(
      plural(
        s.interrupted,
        "step to check (stopped before it finished)",
        "steps to check (stopped before they finished)",
      ),
    );
  if (s.unverified)
    parts.push(
      plural(
        s.unverified,
        "step whose findings could not be verified",
        "steps whose findings could not be verified",
      ),
    );
  return parts.join(", ");
}

// stepCounts is a step's verified and still reported findings. A step that
// never got to verify (left to a person, unchanged, not run) still has all
// its findings reported.
export function stepCounts(s: SummaryStep) {
  const verified = s.resolved.length;
  const still =
    s.resolved.length + s.remaining.length > 0
      ? s.remaining.length
      : Math.max((s.findings ?? []).length - verified, 0);
  return { verified, still };
}

// listedSteps are the steps a run lists one by one: those with no fix are
// shown together (noFixTargets) instead.
export function listedSteps<T extends SummaryStep>(steps: T[]) {
  return steps.filter((s) => s.status !== "no-fix");
}

// noFixUnder is the no-fix group shown under a listed step, its target
// listed once: the target's no-fix findings, or undefined.
export function noFixUnder(s: RunSummary, index: number) {
  return (s.noFixTargets ?? []).find((t) => t.step === index);
}

// noFixGroup is the no-fix targets shown in their own section: those no
// listed step names.
export function noFixGroup(s: RunSummary) {
  return (s.noFixTargets ?? []).filter((t) => t.step < 0);
}

// summaryOf reads a run's summary, working it out from the steps for a
// Core that does not send one.
export function summaryOf(run: {
  summary?: RunSummary;
  steps: SummaryStep[];
}): RunSummary {
  if (run.summary) return run.summary;
  const executable = [
    ...hostActions,
    "update-image",
    "use-fixed-image",
    "rebuild",
    "rebuild-image",
  ];
  const targeted = new Set<string>(),
    verified = new Set<string>(),
    outcomes: Record<string, number> = {};
  let failed = 0,
    manual = 0,
    proposed = 0;
  for (const s of run.steps) {
    outcomes[s.status] = (outcomes[s.status] ?? 0) + 1;
    if (
      ["failed", "rolled-back", "rollback-failed", "stale"].includes(s.status)
    )
      failed++;
    if (s.status === "manual") manual++;
    if (s.status === "proposed") proposed++;
    s.resolved.forEach((id) => verified.add(id));
    if (s.status === "excluded" || !executable.includes(s.action)) continue;
    (s.findings ?? []).forEach((f) => targeted.add(f.id));
  }
  return {
    targeted: targeted.size,
    verified: [...verified].filter((id) => targeted.has(id)).length,
    outcomes,
    failed,
    manual,
    proposed,
    needsYou: manual + proposed,
  };
}
