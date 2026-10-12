// Durable workflows for WeManageIt Actions (Deno, Bun and Node.js).
//
// import { task, action, flow, sleep, step, approval } from "./workflow.ts";
//
// A workflow's main runs again from the start every time it resumes.
// Calls that finished in an earlier run return their recorded results at
// once; the first call that has not run yet suspends the workflow, which
// resumes when that work is done. Between calls, code must make the same
// calls in the same order on every run: put anything that varies (time,
// random numbers, API reads) in step().

type Entry = {
  seq: number;
  kind: string;
  name: string;
  result?: unknown;
  error?: string;
};
type Request = {
  seq: number;
  kind: string;
  name: string;
  args?: unknown[];
  input?: Record<string, unknown>;
  seconds?: number;
  approval?: ApprovalOptions;
};

// ApprovalOptions describe what people see and who may respond.
export type ApprovalOptions = {
  title?: string;
  // description is Markdown shown above the form.
  description?: string;
  // form is an input schema ({ type: "object", properties, required })
  // for the response; without one, any JSON object is accepted.
  form?: Record<string, unknown>;
  // timeoutSeconds is how long to wait: at most 30 days, 7 by default.
  timeoutSeconds?: number;
  // requireAuth lets only signed-in workspace members respond.
  requireAuth?: boolean;
  // disallowSelfApproval stops whoever started the run from approving.
  disallowSelfApproval?: boolean;
  // groups limits responses to members of these workspace groups.
  groups?: string[];
};

// ApprovalResult is what approval() returns once approved.
export type ApprovalResult<T = Record<string, unknown>> = {
  approved: true;
  payload: T;
  approver: string;
  message: string;
};

const g = globalThis as any;
const env = (k: string): string | undefined =>
  g.Deno ? g.Deno.env.get(k) : g.process?.env?.[k];
const mode = env("WMI_WORKFLOW") ?? "";

async function readText(path: string): Promise<string> {
  if (g.Deno) return await g.Deno.readTextFile(path);
  const fs = await import("node:fs");
  return fs.readFileSync(path, "utf8");
}
async function writeText(path: string, text: string) {
  if (g.Deno) return await g.Deno.writeTextFile(path, text);
  const fs = await import("node:fs");
  fs.writeFileSync(path, text);
}
function exit(code: number): never {
  if (g.Deno) g.Deno.exit(code);
  g.process.exit(code);
  throw new Error("unreachable");
}

// A task, action or flow that failed in an earlier run rethrows this.
export class TaskError extends Error {
  step: string;
  constructor(step: string, message: string) {
    super(`${step}: ${message}`);
    this.name = "TaskError";
    this.step = step;
  }
}

const tasks = new Map<string, (...args: any[]) => unknown>();
const done = new Map<number, Entry>();
const requests: Request[] = [];
const steps: Entry[] = [];
let next = 0;
let suspending = false;

if (mode === "orchestrate") {
  const state = JSON.parse(
    (await readText(env("WMI_WORKFLOW_STATE")!)) || "[]",
  ) as Entry[];
  for (const e of state) done.set(e.seq, e);
}

function suspend() {
  if (suspending) return;
  suspending = true;
  // Let calls made together (Promise.all) register first.
  setTimeout(async () => {
    await writeText(
      env("WMI_WORKFLOW_OUT")!,
      JSON.stringify({ suspend: true, requests, steps }),
    );
    const names = requests.map((r) => `${r.kind} ${r.name}`).join(", ");
    console.log(`Suspended until ${names} finish.`);
    exit(0);
  }, 0);
}

function call<T>(kind: string, name: string, extra: Partial<Request>): Promise<T> {
  const seq = next++;
  const e = done.get(seq);
  if (e) {
    if (e.kind !== kind || e.name !== name)
      throw new Error(
        `The workflow changed: call ${seq + 1} was ${e.kind} ${e.name} and is now ${kind} ${name}. Keep calls in the same order on every run.`,
      );
    if (e.error !== undefined) return Promise.reject(new TaskError(name, e.error));
    return Promise.resolve(e.result as T);
  }
  requests.push({ seq, kind, name, ...extra });
  suspend();
  // Never settles: the workflow suspends and replays.
  return new Promise<T>(() => {});
}

// task makes a function of this script a durable task: in a workflow, each
// call runs as its own execution and its result is recorded.
export function task<A extends unknown[], R>(
  name: string,
  fn: (...args: A) => R | Promise<R>,
): (...args: A) => Promise<Awaited<R>> {
  tasks.set(name, fn as (...args: any[]) => unknown);
  return (...args: A) =>
    mode === "orchestrate"
      ? call<Awaited<R>>("task", name, { args })
      : Promise.resolve(fn(...args)) as Promise<Awaited<R>>;
}

// action runs the deployed version of another Action of the workspace.
export function action<T = unknown>(
  name: string,
  input: Record<string, unknown> = {},
): Promise<T> {
  if (mode !== "orchestrate")
    return Promise.reject(new Error("action() runs only in a workflow run"));
  return call<T>("action", name, { input });
}

// flow runs a Flow of the workspace and returns its result.
export function flow<T = unknown>(
  name: string,
  input: Record<string, unknown> = {},
): Promise<T> {
  if (mode !== "orchestrate")
    return Promise.reject(new Error("flow() runs only in a workflow run"));
  return call<T>("flow", name, { input });
}

// sleep waits durably: the workflow suspends without holding a worker and
// resumes after the time passes.
export function sleep(seconds: number): Promise<void> {
  if (mode !== "orchestrate")
    return new Promise((r) => setTimeout(r, seconds * 1000));
  return call<void>("sleep", `${seconds}s`, { seconds });
}

// step runs fn inside the workflow once and records its result, so later
// runs see the same value.
export async function step<T>(name: string, fn: () => T | Promise<T>): Promise<T> {
  if (mode !== "orchestrate") return await fn();
  const seq = next++;
  const e = done.get(seq);
  if (e) {
    if (e.kind !== "step" || e.name !== name)
      throw new Error(
        `The workflow changed: call ${seq + 1} was ${e.kind} ${e.name} and is now step ${name}.`,
      );
    return e.result as T;
  }
  const result = await fn();
  steps.push({ seq, kind: "step", name, result });
  return result;
}

// approval waits until someone approves, through the run view, the
// approvals inbox, the approval page or a resume link, and returns the
// response. A rejection, or no response before the timeout, throws
// TaskError. Names are unique in a run.
export function approval<T = Record<string, unknown>>(
  name: string,
  options: ApprovalOptions = {},
): Promise<ApprovalResult<T>> {
  if (mode !== "orchestrate")
    return Promise.reject(new Error("approval() runs only in a workflow run"));
  return call<ApprovalResult<T>>("approval", name, { approval: options });
}

// approvalUrls returns an approval's links before the workflow waits for
// it, to send to people or other systems: the approval page, and the
// resume and cancel endpoints (POST a JSON body as the response).
export async function approvalUrls(
  name: string,
): Promise<{ page: string; resume: string; cancel: string }> {
  if (mode !== "orchestrate")
    throw new Error("approvalUrls() runs only in a workflow run");
  const key = new TextEncoder().encode(env("WMI_WORKFLOW_RESUME_SECRET")!);
  const k = await crypto.subtle.importKey("raw", key, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const sig = new Uint8Array(await crypto.subtle.sign("HMAC", k, new TextEncoder().encode(name)));
  const token = Array.from(sig, (b) => b.toString(16).padStart(2, "0")).join("");
  const path = `workflow/${encodeURIComponent(env("WMI_WORKFLOW_RUN")!)}/${encodeURIComponent(name)}`;
  const base = env("WMI_WORKFLOW_RESUME_BASE") ?? "";
  return {
    page: `${base}/approve/${path}?token=${token}`,
    resume: `${base}/hooks/approvals/${path}/resume?token=${token}`,
    cancel: `${base}/hooks/approvals/${path}/cancel?token=${token}`,
  };
}

// runTask runs one task in a task execution (used by the wrapper).
export async function runTask(name: string, args: unknown[]): Promise<unknown> {
  const fn = tasks.get(name);
  if (!fn) throw new Error(`No task named ${name} in this script`);
  return await fn(...args);
}
