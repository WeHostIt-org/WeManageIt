// What rotating a secret (docs/SECRETS.md) reads and how the page words it.
import type { Tone } from "../../components/workspace";

export type RotatorField = {
  key: string;
  label: string;
  hint: string;
  required: boolean;
};

export type Rotator = {
  id: string;
  label: string;
  description: string;
  overlap: boolean;
  supplied: boolean;
  fields: RotatorField[];
  sentTo?: string[];
  /** sharedOnly: not for a secret whose other end Core cannot tell. */
  sharedOnly: boolean;
};

export type Policy = {
  enabled: boolean;
  everyDays: number;
  rotator: string;
  /** field: which field of a Credential it rotates. */
  field: string;
  config: Record<string, string>;
  approval: boolean;
  graceMinutes: number;
  batch: number;
  pauseSeconds: number;
  onOffboarding: boolean;
  nextAt: string | null;
  version: number;
  updatedBy: string;
};

export type RunState =
  | "awaiting_approval"
  | "running"
  | "grace"
  | "succeeded"
  | "failed"
  | "rolled_back"
  | "stuck"
  | "closed"
  | "cancelled";

export type Step = {
  name: string;
  target: string;
  state: "running" | "done" | "failed" | "skipped";
  message: string;
  startedAt: string;
  finishedAt: string | null;
};

export type Run = {
  id: string;
  secretId: string;
  secretName: string;
  trigger: "manual" | "scheduled" | "incident" | "offboarding";
  state: RunState;
  reason: string;
  requestedBy: string;
  approver: string;
  jobId: string;
  rotator: string;
  source: string;
  field: string;
  message: string;
  createdAt: string;
  startedAt: string | null;
  graceUntil: string | null;
  finishedAt: string | null;
  /** keepsValues: Core still holds both values, so it can be undone. */
  keepsValues: boolean;
  steps?: Step[];
};

export type Rotation = {
  canRotate: boolean;
  /** fields: a Credential's fields to choose from. */
  fields: string[] | null;
  policy: Policy | null;
  plan: { name: string; target: string }[];
  overlap: boolean;
  runs: Run[];
};

export type IncidentPlan = {
  items: {
    secretId: string;
    name: string;
    source: string;
    rotates: boolean;
    note: string;
    runId: string;
  }[];
  started: number;
};

export const emptyPolicy: Policy = {
  enabled: false,
  everyDays: 90,
  rotator: "generated",
  field: "",
  config: {},
  approval: true,
  graceMinutes: 0,
  batch: 1,
  pauseSeconds: 10,
  onOffboarding: false,
  nextAt: null,
  version: 0,
  updatedBy: "",
};

const states: Record<RunState, { text: string; tone: Tone }> = {
  awaiting_approval: { text: "Waiting for approval", tone: "warn" },
  running: { text: "Running", tone: "neutral" },
  grace: { text: "In its grace period", tone: "good" },
  succeeded: { text: "Rotated", tone: "good" },
  failed: { text: "Failed, nothing changed", tone: "bad" },
  rolled_back: { text: "Rolled back", tone: "warn" },
  stuck: { text: "Stuck, needs a decision", tone: "bad" },
  closed: { text: "Closed by hand", tone: "neutral" },
  cancelled: { text: "Cancelled", tone: "neutral" },
};
export const runState = (r: Pick<Run, "state">) => states[r.state];

const stepStates: Record<Step["state"], { text: string; tone: Tone }> = {
  running: { text: "Running", tone: "neutral" },
  done: { text: "Done", tone: "good" },
  failed: { text: "Failed", tone: "bad" },
  skipped: { text: "Skipped", tone: "neutral" },
};
export const stepState = (s: Pick<Step, "state">) => stepStates[s.state];

export const triggers: Record<Run["trigger"], string> = {
  manual: "By hand",
  scheduled: "Schedule",
  incident: "Incident",
  offboarding: "Owner left",
};

/** moving: the page reads the run again until this is over. */
export const moving = (r: Pick<Run, "state">) => r.state === "running";

/** active: another rotation cannot start yet. */
export const active = (r: Pick<Run, "state">) =>
  ["awaiting_approval", "running", "grace", "stuck"].includes(r.state);

export type Decision = "rollback" | "revoke" | "close";

/** decisions are the ways to settle a run, with what each one does. */
export function decisions(
  r: Pick<Run, "state" | "keepsValues">,
): { action: Decision; label: string; what: string; danger: boolean }[] {
  const rollback = {
    action: "rollback" as const,
    label: "Roll Back",
    what: "Puts the old value back at its source and in Core, and deploys what uses it again.",
    danger: true,
  };
  const revoke = {
    action: "revoke" as const,
    label: "Revoke Old Value",
    what: "Keeps the new value and stops the old one working now. Choose it when everything already uses the new value.",
    danger: true,
  };
  if (r.state === "grace") return [revoke, rollback];
  if (r.state === "stuck") {
    const close = {
      action: "close" as const,
      label: "Close Without Changes",
      what: r.keepsValues
        ? "Changes nothing and forgets both values this rotation kept. Choose it after you repaired it by hand."
        : "Core no longer has the values of this rotation. Choose it once the value Core has now works.",
      danger: true,
    };
    return r.keepsValues ? [rollback, revoke, close] : [close];
  }
  return [];
}

/** newPolicy is what the form starts with for a secret that has none. */
export function newPolicy(rotators: Rotator[], fields: string[]): Policy {
  return {
    ...emptyPolicy,
    rotator: rotators[0]?.id ?? "",
    field: fields[0] ?? "",
  };
}

export function policyProblems(
  p: Policy,
  how?: Rotator,
  fields: string[] = [],
) {
  const out: string[] = [];
  const whole = (v: number, lo: number, hi: number, text: string) => {
    if (!Number.isInteger(v) || v < lo || v > hi) out.push(text);
  };
  whole(p.everyDays, 1, 3650, "Rotate every 1 to 3,650 days.");
  whole(p.graceMinutes, 0, 10080, "The grace period is 0 to 10,080 minutes.");
  whole(p.batch, 1, 50, "Deploy 1 to 50 at a time.");
  whole(p.pauseSeconds, 0, 600, "Pause 0 to 600 seconds.");
  if (!how) out.push("Choose how the secret is rotated.");
  if (fields.length && !fields.includes(p.field))
    out.push("Choose which field is rotated.");
  for (const f of how?.fields ?? [])
    if (f.required && !(p.config[f.key] ?? "").trim())
      out.push(`${f.label} is required.`);
  if (how?.supplied && (p.enabled || p.onOffboarding))
    out.push("A value a person supplies cannot be rotated on its own.");
  return out;
}

/** withRotator changes how a policy rotates: settings of the last rotator
 * and choices the new one cannot follow are dropped. */
export function withRotator(p: Policy, how: Rotator): Policy {
  const config: Record<string, string> = {};
  for (const f of how.fields)
    if (p.config[f.key]) config[f.key] = p.config[f.key];
  return {
    ...p,
    rotator: how.id,
    config,
    ...(how.supplied ? { enabled: false, onOffboarding: false } : {}),
  };
}

/** policyText is the policy in one line. */
export function policyText(p: Policy) {
  const when = p.enabled
    ? `Every ${p.everyDays} ${p.everyDays === 1 ? "day" : "days"}`
    : "Only when someone starts it";
  return p.enabled && p.approval ? when + ", after an approval" : when;
}
