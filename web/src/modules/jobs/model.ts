// The execution model the Executions page and run dialogs share: what a
// run is, how its state reads in words, and how long it took.
import type { Tone } from "../../components/workspace";

export type Job = {
  id: string;
  sequence: number;
  kind: string;
  resource: string;
  label: string;
  actor: string;
  state: "pending" | "running" | "succeeded" | "failed" | "cancelled";
  cancelRequested: boolean;
  interrupted: boolean;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  output?: string;
  parentId?: string;
  stageIndex?: number;
  // Routing and runtime controls.
  tag?: string;
  priority?: number;
  runAfter?: string;
  remote?: boolean;
  peakMemory?: number | null;
  resolvedAt?: string;
  resolvedBy?: string;
  resolution?: string;
  progress?: { percent?: number; message?: string; events: number };
  scrubbed?: boolean;
  // The id of the workspace its kind belongs to, in lists.
  workspace?: string;
  // Why a pending run waits, when Core reports it on the run itself.
  waiting?: Waiting;
};

/** Why a pending execution has not started: a code (dispatcher, paused,
 * scheduled, parent, worker, slots or next), the reason in words, and the
 * page that resolves it when another page does. */
export type Waiting = {
  code: string;
  reason: string;
  link?: string;
  linkLabel?: string;
};

/** Whether Core's jobs dispatcher is looking for work, and if not, why
 * and what to do. */
export type Dispatcher = {
  state: string;
  ok: boolean;
  problem?: string;
  action?: string;
  heartbeat?: string;
  stuck?: { id: string; label: string; since: string; holding: boolean }[];
};
/** GET /api/jobs/summary: the queue at a glance. */
export type Summary = {
  running: number;
  pending: number;
  oldestPendingAt?: string;
  paused: boolean;
  slots: { busy: number; total: number; stuck: number };
  day: {
    succeeded: number;
    failed: number;
    cancelled: number;
    successRate?: number;
    p95Seconds?: number;
  };
  dispatcher: Dispatcher;
  unresolved: number;
  waiting: Record<string, Waiting>;
  kinds: string[];
  people: string[];
  tags: string[];
};

export type Configuration = {
  concurrency: number;
  timeoutMinutes: number;
  paused: boolean;
  coreTags?: string[];
  retentionDays?: number;
  problemRetentionDays?: number;
};

export type Details = { inputs?: unknown; result?: unknown };
export type Link = { url?: string; createdBy: string; expiresAt: string };

export const active = (job: Job) =>
  job.state === "pending" || job.state === "running";

/** The tone a run's state reads in. A resolved failure is handled. */
export function toneOf(job: Job): Tone {
  if (job.resolvedAt) return "neutral";
  if (job.interrupted || job.state === "failed") return "bad";
  if (job.state === "succeeded") return "good";
  if (active(job)) return "warn";
  return "neutral";
}

/** A run's state in words. */
export function stateWords(job: Job) {
  if (job.interrupted) return "Interrupted";
  if (job.cancelRequested && job.state === "running") return "Cancelling";
  const words = {
    pending: "Waiting",
    running: "Running",
    succeeded: "Succeeded",
    failed: "Failed",
    cancelled: "Cancelled",
  }[job.state];
  return job.resolvedAt ? words + " · resolved" : words;
}

/** Seconds a run ran, or has been running; null before it starts. */
export function seconds(job: Job, now = Date.now()) {
  if (!job.startedAt) return null;
  const end = job.finishedAt ? new Date(job.finishedAt).getTime() : now;
  return Math.max(0, (end - new Date(job.startedAt).getTime()) / 1000);
}

/** A duration in words: 4.2 s, 3 min 12 s, 2 h 5 min. */
export function spell(s: number | null | undefined) {
  if (s === null || s === undefined || !Number.isFinite(s)) return "—";
  if (s < 60) return (s < 10 ? s.toFixed(1) : Math.round(s)) + " s";
  if (s < 3600) {
    const m = Math.floor(s / 60);
    const rest = Math.round(s % 60);
    return rest ? `${m} min ${rest} s` : `${m} min`;
  }
  const h = Math.floor(s / 3600);
  const m = Math.round((s % 3600) / 60);
  return m ? `${h} h ${m} min` : `${h} h`;
}

/** Formats bytes as MiB/GiB. */
export function memory(bytes?: number | null) {
  if (!bytes) return "—";
  const mib = bytes / 1048576;
  return mib >= 1024
    ? (mib / 1024).toFixed(1) + " GiB"
    : mib.toFixed(0) + " MiB";
}

/** Where a run came from, when it has a page of its own. */
export type Source = { kind: "action" | "flow" | "procedure"; id: string };
export function sourceOf(job: Job): Source | null {
  const [type, id] = job.resource.split(":");
  if (!id) return null;
  if (job.kind === "action.run" && type === "action")
    return { kind: "action", id };
  if (job.kind === "flow.run" && type === "flow") return { kind: "flow", id };
  if (job.kind === "procedure.run" && type === "procedure")
    return { kind: "procedure", id };
  return null;
}
