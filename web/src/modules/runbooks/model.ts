// Runbooks: step-by-step procedures people work through (docs/RUNBOOKS.md).

import { formatDateTime } from "../../lib/datetime";
export type StepKind =
  | "instruction"
  | "check"
  | "input"
  | "action"
  | "procedure"
  | "flow"
  | "approval";

export type Answer = { label: string; pass: boolean };
export type Field = {
  name: string;
  label: string;
  type: "text" | "number" | "choice" | "secret";
  choices?: string[];
  required?: boolean;
};
export type Step = {
  id: string;
  kind: StepKind;
  title: string;
  section?: string;
  body?: string;
  optional?: boolean;
  changes?: boolean;
  minutes?: number;
  answers?: Answer[];
  noteRequired?: boolean;
  onFail?: string;
  fields?: Field[];
  item?: string;
  arguments?: Record<string, unknown>;
  passWhen?: string;
  groups?: string[];
  roles?: string[];
  hours?: number;
};
export type Definition = { steps: Step[] };
export type Link = { kind: string; ref: string; name?: string };
export type Progress = { done: number; total: number; current?: string };
export type RunInfo = {
  id: string;
  number: number;
  state: RunState;
  startedAt: string;
  progress: Progress;
};
export type Runbook = {
  id: string;
  workspaceId: string;
  folderId: string | null;
  name: string;
  description: string;
  owner: string;
  published: number;
  definition?: Definition;
  draft?: Definition;
  draftBy?: string;
  draftAt?: string;
  links: Link[];
  version: number;
  updatedAt: string;
  deletedAt?: string;
  lastRun?: RunInfo;
  openRuns: number;
  can: string[];
  /** The ids of the workspaces its links are about, in the list. */
  workspaces?: string[];
};
export type Version = {
  version: number;
  changeNote: string;
  publishedBy: string;
  publishedAt: string;
  definition?: Definition;
};
export type RunState = "running" | "completed" | "failed" | "abandoned";
export type StepState =
  "pending" | "running" | "waiting" | "done" | "skipped" | "failed";
export type Attempt = {
  attempt: number;
  state: StepState;
  actor?: string;
  answer?: Record<string, unknown>;
  note?: string;
  jobId?: string;
  message?: string;
  startedAt: string | null;
  finishedAt: string | null;
};
export type RunStep = Omit<Attempt, "state"> & {
  stepId: string;
  position: number;
  state: StepState;
  claimedBy?: string;
  approvalId?: string;
  output?: string;
  result?: unknown;
  attempts?: Attempt[];
};
export type Run = {
  id: string;
  number: number;
  runbookId: string;
  runbookName: string;
  version: number;
  current: number;
  test: boolean;
  workspaceId: string;
  title: string;
  subject?: { kind: string; id: string; name: string; serverId?: string };
  incident?: { id: string; number: number };
  state: RunState;
  inputs: Record<string, unknown>;
  startedBy: string;
  startedAt: string;
  finishedAt: string | null;
  finishedBy?: string;
  finishNote?: string;
  rev: number;
  definition?: Definition;
  steps?: RunStep[];
  progress: Progress;
  participants?: string[];
  can: string[];
};
export type Suggestion = {
  runbookId: string;
  name: string;
  description: string;
  reason: string;
  score: number;
  can: string[];
};
export type Suggestions = { runbooks: Suggestion[]; runs: Run[] };

export const kindLabels: Record<StepKind, string> = {
  instruction: "Instruction",
  check: "Check",
  input: "Input",
  action: "Run Action",
  procedure: "Run Procedure",
  flow: "Run Flow",
  approval: "Approval",
};

export const kindHints: Record<StepKind, string> = {
  instruction: "Text to read and follow, marked done by hand.",
  check: "A question whose answers pass or fail.",
  input: "Values to record, used by later steps as {{inputs.name}}.",
  action: "Runs an Action as the person who runs the step.",
  procedure: "Runs a Procedure as the person who runs the step.",
  flow: "Runs a Flow as the person who runs the step.",
  approval: "Waits for someone else to approve.",
};

export const linkLabels: Record<string, string> = {
  environment: "Server",
  stack: "Stack",
  asset: "Inventory Asset",
  tag: "Server Tag",
  "alert-type": "Alert Type",
  alerter: "Alerter",
  workspace: "Workspace",
};

export const runsItem = (k: StepKind) =>
  k === "action" || k === "procedure" || k === "flow";

/** Whether a step changes something: Run steps unless marked otherwise. */
export const makesChange = (s: Step) => s.changes ?? runsItem(s.kind);

export const stateWords: Record<StepState, string> = {
  pending: "Not started",
  running: "Running",
  waiting: "Waiting for approval",
  done: "Done",
  skipped: "Skipped",
  failed: "Failed",
};

export const runWords: Record<RunState, string> = {
  running: "In progress",
  completed: "Completed",
  failed: "Failed",
  abandoned: "Abandoned",
};

export function stepTone(s: StepState) {
  switch (s) {
    case "done":
      return "good" as const;
    case "failed":
      return "bad" as const;
    case "running":
    case "waiting":
      return "warn" as const;
    case "skipped":
      return "neutral" as const;
  }
  return "unknown" as const;
}

export function runTone(s: RunState) {
  return s === "completed"
    ? ("good" as const)
    : s === "running"
      ? ("warn" as const)
      : s === "failed"
        ? ("bad" as const)
        : ("neutral" as const);
}

/** A new step ID that is not taken: kind-1, kind-2 … */
export function newStepId(steps: Step[], kind: StepKind) {
  const taken = new Set(steps.map((s) => s.id));
  for (let n = steps.length + 1; ; n++) {
    const id = `${kind}-${n}`;
    if (!taken.has(id)) return id;
  }
}

export function newStep(steps: Step[], kind: StepKind): Step {
  const s: Step = { id: newStepId(steps, kind), kind, title: "" };
  if (kind === "check")
    s.answers = [
      { label: "Yes", pass: true },
      { label: "No", pass: false },
    ];
  if (kind === "input")
    s.fields = [{ name: "value", label: "Value", type: "text" }];
  if (kind === "approval") s.hours = 24;
  return s;
}

/** Moves a step up (-1) or down (+1). */
export function move<T>(list: T[], index: number, by: number): T[] {
  const to = index + by;
  if (to < 0 || to >= list.length) return list;
  const out = list.slice();
  [out[index], out[to]] = [out[to], out[index]];
  return out;
}

/** The fields of the Input steps before position, by name. */
export function inputsBefore(steps: Step[], position: number) {
  return steps
    .slice(0, position)
    .flatMap((s) => (s.kind === "input" ? (s.fields ?? []) : []))
    .map((f) => f.name);
}

/** The first step that is neither done nor skipped. */
export function currentStep(run: Run) {
  return run.steps?.find((s) => s.state !== "done" && s.state !== "skipped");
}

/** Which steps changed between two definitions, by step ID. */
export function compare(before: Definition | undefined, after: Definition) {
  const old = new Map((before?.steps ?? []).map((s) => [s.id, s]));
  const now = new Set(after.steps.map((s) => s.id));
  const out: {
    id: string;
    title: string;
    change: "added" | "changed" | "removed" | "same";
  }[] = [];
  for (const s of after.steps) {
    const was = old.get(s.id);
    out.push({
      id: s.id,
      title: s.title,
      change: !was
        ? "added"
        : JSON.stringify(was) === JSON.stringify(s)
          ? "same"
          : "changed",
    });
  }
  for (const [id, s] of old)
    if (!now.has(id)) out.push({ id, title: s.title, change: "removed" });
  return out;
}

/** A Markdown summary of a run, for tickets and incident reviews. */
export function summary(run: Run) {
  const lines = [
    `# ${run.title}`,
    "",
    `RUN-${run.number} · ${run.runbookName} version ${run.version || "draft"} · ${runWords[run.state]}`,
    `Started by ${run.startedBy} at ${formatDateTime(run.startedAt)}`,
  ];
  if (run.subject) lines.push(`Subject: ${run.subject.name}`);
  if (run.incident) lines.push(`Incident: INC-${run.incident.number}`);
  lines.push("");
  for (const def of run.definition?.steps ?? []) {
    const s = run.steps?.find((x) => x.stepId === def.id);
    if (!s) continue;
    const box =
      s.state === "done" ? "[x]" : s.state === "skipped" ? "[-]" : "[ ]";
    let line = `- ${box} ${def.title} (${stateWords[s.state]}`;
    if (s.actor) line += `, ${s.actor}`;
    line += ")";
    const answer = (s.answer as { answer?: string } | undefined)?.answer;
    if (answer) line += `: ${answer}`;
    if (s.note) line += ` — ${s.note}`;
    if (s.message) line += ` — ${s.message}`;
    lines.push(line);
  }
  if (run.finishNote) lines.push("", run.finishNote);
  return lines.join("\n");
}

export const runbookHash = (id: string, tab = "steps") =>
  `#runbook/${id}/${tab}`;
export const runHash = (number: number) => `#runbook-run/${number}`;

export type Route =
  | { kind: "list"; tab: "runbooks" | "runs" }
  | { kind: "runbook"; id: string; tab: string }
  | { kind: "run"; number: string };

export function routeFromLocation(hash = location.hash): Route {
  const [head, a, b] = hash.slice(1).split("/");
  if (head === "runbook" && a)
    return { kind: "runbook", id: a, tab: b || "steps" };
  if (head === "runbook-run" && a) return { kind: "run", number: a };
  return {
    kind: "list",
    tab: hash.includes("tab=runs") ? "runs" : "runbooks",
  };
}
