// Recovery runs (docs/RECOVERY.md#running-a-plan): the API's shapes and the
// pure helpers the live run view uses.
import type { Tone } from "../../components/workspace";
import type { StepType } from "./planModel";
import type { Cleanup, DrillResult } from "./drillModel";

export type RunState =
  | "approval"
  | "running"
  | "paused"
  | "attention"
  | "succeeded"
  | "finished_skipped"
  | "cancelled"
  | "rolled_back"
  | "failed"
  | "rejected";

export type StepState =
  | "pending"
  | "starting"
  | "running"
  | "waiting"
  | "succeeded"
  | "failed"
  | "skipped"
  | "cancelled"
  | "decision";

export type Evidence = {
  at: string;
  kind: string;
  text: string;
  link?: string;
  // A picture kept with the run, by ID.
  picture?: string;
};

export type RunStep = {
  cutover?: CutoverState;
  stepId: string;
  title: string;
  type: StepType;
  stage: string;
  stageIndex: number;
  rollback: boolean;
  state: StepState;
  attempt: number;
  tries: number;
  owner: string;
  optional: boolean;
  destructive: boolean;
  replaces: string;
  message: string;
  link: string;
  doneBy: string;
  retriedBy: string;
  startedAt: string | null;
  finishedAt: string | null;
  deadline: string | null;
  notBefore: string | null;
  dependsOn: string[];
  evidence: Evidence[];
  instructions: string;
  canComplete: boolean;
  // skipBy says who skipped the step: engine (something it waits for did
  // not succeed), condition or person.
  skipBy: "" | "engine" | "condition" | "person";
  // snapshot names the backup a restore step restores.
  snapshot: string;
  // stillRunning says work the step started could not be stopped.
  stillRunning: boolean;
};

export type RunEvent = {
  id: number;
  at: string;
  actor: string;
  kind: string;
  stepId: string;
  message: string;
};

export type NextAction = {
  kind:
    | "wait"
    | "resume"
    | "decide"
    | "retry"
    | "complete"
    | "approval"
    | "rollback"
    | "none";
  stepId: string;
  text: string;
};

export type ServiceTime = {
  key: string;
  name: string;
  rtoMinutes: number;
  seconds: number | null;
  within: boolean | null;
};

export type RunSummary = {
  id: string;
  planId: string;
  planName: string;
  planVersion: number;
  state: RunState;
  mode: "forward" | "rollback";
  environment: string;
  reason: string;
  breakGlass: boolean;
  startedBy: string;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  steps: number;
  done: number;
  // kind is live (a real recovery) or drill (a rehearsal on a drill target).
  kind: "live" | "drill";
};

export type Run = Omit<RunSummary, "steps"> & {
  outcome: string;
  approvalId: string;
  version: number;
  steps: RunStep[];
  events: RunEvent[];
  next: NextAction;
  measured: {
    elapsedSeconds: number;
    rtoMinutes: number;
    services: ServiceTime[];
  };
  hasRollback: boolean;
  canAct: boolean;
  // Set when the run's append-only record was changed in the database.
  recordProblem?: string;
  // Drills only.
  drillTarget?: string;
  // What a cloud drill's server cost, a decimal in drillCurrency.
  drillCost?: string;
  drillCurrency?: string;
  cleanup?: Cleanup;
  leftovers?: string[];
  results?: DrillResult[];
};

export type RunPreview = {
  version: number;
  hash: string;
  destructive: {
    stepId: string;
    title: string;
    replaces: string;
    rollback: boolean;
  }[];
  confirm: string;
  needsApproval: boolean;
  canBreakGlass: boolean;
  frozen: boolean;
  frozenReason: string;
  problems: string[];
  activeRun: string;
  environments: string[];
  canRun: boolean;
  restores: RestoreChoice[];
  cutovers?: CutoverPreview[];
};

// SavedRecord is a record a cutover changes: the value it held when the
// run started (from) and the one it gets (docs/RECOVERY.md#cutover).
export type SavedRecord = {
  zone: string;
  zoneName: string;
  id: string;
  type: string;
  name: string;
  from: string;
  fromTtl: number;
  to: string;
  ttl: number;
  outside: boolean;
  applied: boolean;
};

export type CutoverState = {
  provider: string;
  providerName: string;
  maintenance?: string;
  records: SavedRecord[];
  minutes: number;
  appliedAt?: string;
  checkedAt?: string;
  revertedAt?: string;
  revertedBy?: string;
  // history are earlier rounds of a step run again after a revert.
  history?: { appliedAt?: string; revertedAt?: string; revertedBy?: string }[];
  // switched says the step's records hold the values it set now.
  switched: boolean;
  canRevert: boolean;
};

export type CutoverPreview = CutoverState & {
  stepId: string;
  title: string;
  type: string;
  key: string;
  problem?: string;
};

// ttlText says a TTL in words; 0 keeps the record's own.
export function ttlText(seconds: number) {
  if (!seconds) return "its own TTL";
  if (seconds % 3600 === 0) return `${seconds / 3600} h`;
  if (seconds % 60 === 0) return `${seconds / 60} min`;
  return `${seconds} s`;
}

export type RestoreChoice = {
  stepId: string;
  title: string;
  snapshot: string;
  label: string;
  problem?: string;
};

export type StepNote = { stepId: string; title: string; note: string };
export type CancelReport = {
  state: string;
  done: StepNote[];
  stopped: StepNote[];
  notStarted: StepNote[];
  rollback: boolean;
};

const runStates: Record<RunState, [string, Tone]> = {
  approval: ["Waiting for Approval", "warn"],
  running: ["Running", "neutral"],
  paused: ["Paused", "warn"],
  attention: ["Needs Someone", "bad"],
  succeeded: ["Succeeded", "good"],
  finished_skipped: ["Finished with Skipped Steps", "warn"],
  cancelled: ["Cancelled", "neutral"],
  rolled_back: ["Rolled Back", "neutral"],
  failed: ["Failed", "bad"],
  rejected: ["Not Approved", "neutral"],
};

export function runStatus(state: RunState, mode = "forward"): [string, Tone] {
  if (mode === "rollback" && (state === "running" || state === "attention"))
    return state === "running"
      ? ["Rolling Back", "warn"]
      : ["Rollback Needs Someone", "bad"];
  return runStates[state] ?? [state, "neutral"];
}

const stepStates: Record<StepState, [string, Tone]> = {
  pending: ["Not Started", "neutral"],
  starting: ["Starting", "neutral"],
  running: ["Running", "neutral"],
  waiting: ["Waiting", "warn"],
  succeeded: ["Succeeded", "good"],
  failed: ["Failed", "bad"],
  skipped: ["Skipped", "neutral"],
  cancelled: ["Cancelled", "neutral"],
  decision: ["Needs a Decision", "bad"],
};

export function stepStatus(state: StepState, skipBy = ""): [string, Tone] {
  if (state === "skipped" && skipBy === "engine")
    return ["Skipped After a Failure", "warn"];
  return stepStates[state] ?? [state, "neutral"];
}

// staleAfter is how long the run view trusts what it last read: after
// that it says the data may be out of date.
export const staleAfterSeconds = 30;

// isStale says the data read at readAt is older than staleAfterSeconds.
export function isStale(readAt: number, now: number) {
  return now - readAt > staleAfterSeconds * 1000;
}

export function activeRun(state: RunState) {
  return ["approval", "running", "paused", "attention"].includes(state);
}

// duration writes seconds as hours and minutes, or minutes and seconds.
export function duration(seconds: number) {
  const s = Math.max(0, Math.floor(seconds));
  const h = Math.floor(s / 3600),
    m = Math.floor((s % 3600) / 60),
    r = s % 60;
  if (h > 0) return `${h} h ${m} min`;
  if (m > 0) return `${m} min ${r} s`;
  return `${r} s`;
}

// objectiveText says how a measured time compares with its RTO.
export function objectiveText(t: ServiceTime) {
  if (t.seconds === null)
    return t.rtoMinutes ? "Not back yet" : "Not back yet; no RTO";
  const took = duration(t.seconds);
  if (!t.rtoMinutes) return `Back after ${took}; no RTO set`;
  return t.within
    ? `Back after ${took}, within the RTO of ${t.rtoMinutes} min`
    : `Back after ${took}, over the RTO of ${t.rtoMinutes} min`;
}

// current is the step to look at now: the one the next action names, else
// the first that is under way.
export function currentStep(run: Run): RunStep | undefined {
  if (run.next.stepId)
    return run.steps.find((s) => s.stepId === run.next.stepId);
  return run.steps.find((s) =>
    ["starting", "running", "waiting"].includes(s.state),
  );
}

// stagesOf groups a run's steps by stage, rollback stages last.
export function stagesOf(run: Run) {
  const out: {
    name: string;
    index: number;
    rollback: boolean;
    steps: RunStep[];
  }[] = [];
  for (const s of run.steps) {
    let st = out.find((x) => x.index === s.stageIndex);
    if (!st) {
      st = {
        name: s.stage,
        index: s.stageIndex,
        rollback: s.rollback,
        steps: [],
      };
      out.push(st);
    }
    st.steps.push(s);
  }
  return out.sort((a, b) => a.index - b.index);
}

// safeLink keeps only links inside WeManageIt (#Page).
export function safeLink(link: string) {
  return link.startsWith("#") ? link : "";
}

export function runsLink(run = "") {
  return "#Recovery%20runs" + (run ? "?run=" + encodeURIComponent(run) : "");
}
