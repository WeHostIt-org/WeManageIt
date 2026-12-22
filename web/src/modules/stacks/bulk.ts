// Bulk actions on saved Stacks (Compose Stacks list): which selected
// Stacks an action applies to and why the others are skipped, the
// requests each action makes, and a runner that keeps only a few
// executions in flight at once. Every Stack's action is its own
// execution through the same endpoint the single action uses, so it
// appears in Executions and the audit trail as it does today.
import type { Row } from "./filters";

export const BULK_ACTIONS = [
  "update",
  "deploy",
  "pull",
  "start",
  "stop",
  "restart",
] as const;
export type BulkAction = (typeof BULK_ACTIONS)[number];

export const BULK_LABELS: Record<BulkAction, string> = {
  update: "Update",
  deploy: "Deploy",
  pull: "Pull Images",
  start: "Start",
  stop: "Stop",
  restart: "Restart",
};

/** How many executions run at once. */
export const BULK_LIMIT = 3;

/** skipReason says why an action does not apply to a Stack, or "". */
export function skipReason(action: BulkAction, row: Row): string {
  const s = row.status;
  if (!s) return "";
  switch (action) {
    case "start":
      if (s.containers === 0) return "No containers yet; deploy it first";
      if (s.state === "running") return "Already running";
      return "";
    case "stop":
      if (s.containers === 0 || s.state === "stopped") return "Not running";
      return "";
    case "restart":
      if (s.containers === 0) return "No containers yet; deploy it first";
      return "";
  }
  return "";
}

export type BulkPlan = {
  run: Row[];
  skipped: { row: Row; reason: string }[];
};

/** plan splits the selected Stacks into those the action runs on and
 * those it skips, with the reason. blockedOn says why a Server cannot be
 * used now. */
export function plan(
  action: BulkAction,
  rows: Row[],
  blockedOn: (server: string) => string = () => "",
): BulkPlan {
  const out: BulkPlan = { run: [], skipped: [] };
  for (const row of rows) {
    const reason =
      blockedOn(row.stack.environmentId) || skipReason(action, row);
    if (reason) out.skipped.push({ row, reason });
    else out.run.push(row);
  }
  return out;
}

/** A request one step of an action makes: POST /stacks/{id}/{action}. */
export type BulkStep = { action: string; body: Record<string, unknown> };

/** steps are the executions an action runs for one Stack, in order:
 * Update pulls every image again and deploys; Restart stops, then
 * starts once the stop has finished. */
export function steps(action: BulkAction, version: number): BulkStep[] {
  const body = { version, services: [] as string[] };
  switch (action) {
    case "update":
      return [{ action: "deploy", body: { ...body, pull: true } }];
    case "restart":
      return [
        { action: "stop", body },
        { action: "start", body },
      ];
    default:
      return [{ action, body }];
  }
}

/** The Compose operations an action runs, for change windows. */
export function gateKinds(action: BulkAction): string[] {
  return [...new Set(steps(action, 0).map((s) => "compose." + s.action))];
}

/** The impact operation of an action (inventory's registry). */
export function impactOperation(action: BulkAction): string {
  return action === "stop"
    ? "stop"
    : action === "restart"
      ? "restart"
      : action === "start"
        ? ""
        : "upgrade";
}

export type OutcomeState =
  "waiting" | "running" | "done" | "failed" | "skipped";

/** One Stack's outcome in a bulk run. */
export type Outcome = {
  id: string;
  name: string;
  state: OutcomeState;
  message: string;
  job?: string;
};

export const OUTCOME_LABELS: Record<OutcomeState, string> = {
  waiting: "Waiting",
  running: "Running",
  done: "Done",
  failed: "Failed",
  skipped: "Skipped",
};

/** refused says whether an error refuses the Stack rather than failing
 * it: no permission, or a lock held by another owner. */
export function refused(status: number | undefined) {
  return status === 403 || status === 409 || status === 423;
}

/** lastLine is the last non-empty line of an execution's output, the
 * error a failed execution ended with. */
export function lastLine(output: string | undefined): string {
  const lines = (output ?? "")
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
  return lines[lines.length - 1] ?? "";
}

/** runLimited calls fn for each item with at most limit in flight,
 * starting the next as each one ends; stop() true starts no more. */
export async function runLimited<T>(
  items: T[],
  limit: number,
  fn: (item: T) => Promise<void>,
  stop: () => boolean = () => false,
): Promise<void> {
  let next = 0;
  const worker = async () => {
    while (next < items.length && !stop()) {
      const item = items[next++];
      await fn(item);
    }
  };
  await Promise.all(
    Array.from({ length: Math.max(1, Math.min(limit, items.length)) }, worker),
  );
}

/** Rows to select: those with image updates, or drifted from Git. */
export const withUpdates = (rows: Row[]) =>
  rows.filter((r) => r.updates).map((r) => r.stack.id);
export const drifted = (rows: Row[]) =>
  rows.filter((r) => !!r.drift).map((r) => r.stack.id);

/** suggested is the action the bar leads with: Update when a selected
 * Stack has image updates, otherwise Deploy. */
export function suggested(rows: Row[]): BulkAction {
  return rows.some((r) => r.updates) ? "update" : "deploy";
}
