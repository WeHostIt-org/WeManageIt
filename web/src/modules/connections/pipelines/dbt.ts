// The dbt API's types, and how the page words what dbt did.
import type { Tone } from "../../../components/workspace";

export type DbtResult = {
  id: string;
  status: string;
  seconds: number;
  message: string;
  failures: number;
};
export type DbtNode = {
  id: string;
  name: string;
  kind: string;
  path: string;
  package: string;
  relation: string;
  materialized: string;
  description: string;
  tags: string[] | null;
  columns: string[] | null;
  reads: string[] | null;
  tests: { id: string; name: string; column: string }[] | null;
  last: DbtResult | null;
  lastAt: string | null;
  testResults: DbtResult[];
};
export type DbtRun = {
  id: string;
  command: string;
  select: string;
  fullRefresh: boolean;
  reason: string;
  actor: string;
  commit: string;
  edited: number;
  state: string;
  error: string;
  passed: number;
  failed: number;
  skipped: number;
  results: DbtResult[];
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  log: string;
};
export type DbtSettings = {
  name: string;
  description: string;
  url: string;
  branch: string;
  folder: string;
  gitUser: string;
  connection: string;
  schema: string;
  threads: number;
  timeoutMinutes: number;
  tag: string;
  environmentId: string;
  schedule: string;
  timezone: string;
  scheduleSelect: string;
  pullFirst: boolean;
};
export type DbtProject = DbtSettings & {
  id: string;
  hasGitToken: boolean;
  commit: string;
  pulledAt: string | null;
  nextRun: string | null;
  scheduleError: string;
  owner: string;
  version: number;
  models: number;
  lastRun: DbtRun | null;
};
export type DbtFile = { path: string; size: number; change: string };
export type DbtDetail = DbtProject & {
  files: DbtFile[];
  graph: DbtNode[];
  graphAt: string | null;
  graphError: string;
  graphStale: boolean;
  reading: string;
  runs: DbtRun[];
};

export const seconds = (n: number) =>
  n >= 60
    ? `${Math.floor(n / 60)} min ${Math.round(n % 60)} s`
    : n > 0 && n < 0.1
      ? "under 0.1 s"
      : `${n < 10 ? Math.round(n * 10) / 10 : Math.round(n)} s`;

const title = (s: string) => s.charAt(0).toUpperCase() + s.slice(1);

// kindOf says what a node is, in words.
export function kindOf(n: DbtNode) {
  switch (n.kind) {
    case "model":
      return title(n.materialized || "model");
    default:
      return title(n.kind);
  }
}

const good = ["success", "pass", "no-op"];

// nodeState sums a node up by its newest results: a failed test counts
// against a model that was built.
export function nodeState(n: DbtNode): { tone: Tone; text: string } | null {
  const failing = n.testResults.filter(
    (r) => r.status === "fail" || r.status === "error",
  ).length;
  if (n.last && !good.includes(n.last.status))
    return n.last.status === "skipped"
      ? { tone: "warn", text: "Skipped" }
      : { tone: "bad", text: "Failed" };
  if (failing)
    return {
      tone: "bad",
      text: `${failing} test${failing === 1 ? "" : "s"} failed`,
    };
  if (!n.last)
    return n.testResults.length ? { tone: "good", text: "Tests passed" } : null;
  return { tone: "good", text: `Built in ${seconds(n.last.seconds)}` };
}

export const testText = (r: DbtResult) =>
  r.status === "fail"
    ? `failed, ${r.failures} row${r.failures === 1 ? "" : "s"}`
    : r.status === "pass"
      ? "passed"
      : r.status === "error"
        ? "could not run"
        : r.status;

// commandOf writes a run the way a person would type it.
export const commandOf = (
  r: Pick<DbtRun, "command" | "select" | "fullRefresh">,
) =>
  `dbt ${r.command}${r.select ? ` -s ${r.select}` : ""}${r.fullRefresh ? " --full-refresh" : ""}`;

export function outcome(r: DbtRun): { tone: Tone; text: string } {
  if (r.state === "pending" || r.state === "running")
    return {
      tone: "warn",
      text: r.state === "pending" ? "Waiting" : "Running",
    };
  if (r.state === "cancelled") return { tone: "neutral", text: "Stopped" };
  const parts = [
    r.passed && `${r.passed} passed`,
    r.failed && `${r.failed} failed`,
    r.skipped && `${r.skipped} skipped`,
  ].filter(Boolean);
  return {
    tone: r.state === "succeeded" ? "good" : "bad",
    text:
      parts.join(", ") ||
      (r.state === "succeeded" ? "Nothing to do" : r.error || "Failed"),
  };
}

// projectFiles reads the text files of a chosen folder, by their path from
// the folder that holds dbt_project.yml. Core leaves out what dbt builds.
const built =
  /(^|\/)(target|dbt_packages|dbt_modules|logs|\.git|\.venv|venv|node_modules|__pycache__)\//;
export function projectPaths(paths: string[]): Record<string, string> {
  const root = paths
    .filter((p) => /(^|\/)dbt_project\.yml$/.test(p) && !built.test(p))
    .sort((a, b) => a.split("/").length - b.split("/").length)[0];
  if (!root) return {};
  const base = root.slice(0, -"dbt_project.yml".length);
  const out: Record<string, string> = {};
  for (const p of paths) {
    if (!p.startsWith(base)) continue;
    const rel = p.slice(base.length);
    if (!built.test(rel) && !/(^|\/)(profiles\.yml|\.env)$/.test(rel))
      out[p] = rel;
  }
  return out;
}
