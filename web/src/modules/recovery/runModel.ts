// Recovery runs (docs/RECOVERY.md#running-a-plan): the API's shapes and the
// pure helpers the live run view uses.
import type { Tone } from "../../components/workspace";
import type { StepType } from "./planModel";

export type RunState =
  | "approval"
  | "running"
  | "paused"
  | "attention"
  | "rollback"
  | "succeeded"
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
};

export type RunStep = {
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
  startedAt: string | null;
  finishedAt: string | null;
  deadline: string | null;
  notBefore: string | null;
  dependsOn: string[];
  evidence: Evidence[];
  instructions: string;
  canComplete: boolean;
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
  environment: string;
  reason: string;
  breakGlass: boolean;
  startedBy: string;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  steps: number;
  done: number;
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
  rollback: ["Rolling Back", "warn"],
  succeeded: ["Succeeded", "good"],
  cancelled: ["Cancelled", "neutral"],
  rolled_back: ["Rolled Back", "neutral"],
  failed: ["Failed", "bad"],
  rejected: ["Not Approved", "neutral"],
};

export function runStatus(state: RunState): [string, Tone] {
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

export function stepStatus(state: StepState): [string, Tone] {
  return stepStates[state] ?? [state, "neutral"];
}

export function activeRun(state: RunState) {
  return ["approval", "running", "paused", "attention", "rollback"].includes(
    state,
  );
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
