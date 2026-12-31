// What the CI Pipelines page works out from Core's answer
// (docs/CI-PIPELINES.md).
import { dayKeyIn, shownZone } from "../../lib/datetime";

export type State =
  | "running"
  | "queued"
  | "waiting"
  | "failed"
  | "passed"
  | "canceled"
  | "skipped"
  | "pending";
export type Project = {
  key: string;
  name: string;
  provider: string;
  account: string;
  url: string;
  activeAt: string;
};
export type Pipeline = {
  project: string;
  id: number;
  number: number;
  ref: string;
  title: string;
  workflow: string;
  by: string;
  state: State;
  url: string;
  stages: { name: string; state: State }[] | null;
  createdAt: string;
  startedAt: string | null;
  finishedAt: string | null;
  seconds: number;
  usual: number;
};
export type Job = {
  id: number;
  name: string;
  stage: string;
  state: State;
  url: string;
  optional: boolean;
  startedAt: string | null;
  finishedAt: string | null;
};
export type Layout = "state" | "project";
export type Preferences = {
  projects: string[];
  layout: Layout;
  names: string[];
  follow: boolean;
};
export type Problem = { name: string; message: string };
export type View = {
  projects: Project[];
  pipelines: Pipeline[];
  problems: Problem[];
  hidden: number;
  preferences: Preferences;
  manage: boolean;
  accounts: number;
  at: string;
};
export type Act = "retry" | "cancel" | "approve";
export type Detail = {
  pipeline: Pipeline;
  jobs: Job[];
  gates: string[];
  can: Act[];
};

export type Show = "all" | "unfinished" | "failed";

export const providerName = (p: string) =>
  p === "gitlab" ? "GitLab" : p === "github" ? "GitHub" : "Gitea";

export const unfinished = (p: Pipeline) =>
  p.state === "running" || p.state === "queued" || p.state === "waiting";

/** person names who started a pipeline; a project's token has a user with
 * a name nobody knows. */
export const person = (by: string) =>
  /^(project|group)_\d+_bot/.test(by) ? "access token" : by;

/** matches finds a pipeline by its branch, title, person, number, workflow or
 * project. */
export function matches(p: Pipeline, project: string, q: string) {
  const text = [
    project,
    p.ref,
    p.title,
    p.workflow,
    person(p.by),
    "#" + p.number,
  ]
    .join("\n")
    .toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .every((w) => text.includes(w));
}

/** today tells whether a moment is on this day, in the person's zone. */
export function today(at: string | null, now = Date.now(), zone = shownZone()) {
  if (!at) return false;
  const key = dayKeyIn(zone);
  return key(new Date(at).getTime()) === key(now);
}

/** isOver tells whether a failed pipeline no longer needs anyone: a newer
 * one of its branch and workflow passed, or is on its way. */
export const isOver = (p: Pipeline, all: Pipeline[]) =>
  all.some(
    (q) =>
      q.project === p.project &&
      q.ref === p.ref &&
      q.workflow === p.workflow &&
      new Date(q.createdAt) > new Date(p.createdAt) &&
      (q.state === "passed" || unfinished(q)),
  );

export type Section = { title: string; items: Pipeline[] };

/** sections sorts pipelines by what is happening: what runs, what needs a
 * person, what finished today and, when that is little, what came before. */
export function sections(
  list: Pipeline[],
  all: Pipeline[],
  now = Date.now(),
  zone = shownZone(),
): Section[] {
  const running = list.filter(
      (p) => p.state === "running" || p.state === "queued",
    ),
    needs = list.filter(
      (p) =>
        p.state === "waiting" ||
        (p.state === "failed" &&
          today(p.finishedAt, now, zone) &&
          !isOver(p, all)),
    ),
    rest = list.filter((p) => !unfinished(p) && !needs.includes(p)),
    done = rest.filter((p) => today(p.finishedAt, now, zone)),
    before = rest.filter((p) => !done.includes(p)).slice(0, 10);
  return [
    { title: "Running Now", items: running },
    { title: "Needs You", items: needs },
    { title: "Finished Today", items: done },
    { title: "Earlier", items: before },
  ].filter((s) => s.items.length);
}

/** counts are the numbers on top of the page. */
export function counts(
  all: Pipeline[],
  now = Date.now(),
  zone = shownZone(),
): Record<"running" | "queued" | "waiting" | "failed", number> {
  const n = (s: State) => all.filter((p) => p.state === s).length;
  return {
    running: n("running"),
    queued: n("queued"),
    waiting: n("waiting"),
    failed: all.filter(
      (p) => p.state === "failed" && today(p.finishedAt, now, zone),
    ).length,
  };
}

/** took writes a duration as people say it. */
export function took(seconds: number) {
  if (seconds < 60) return Math.max(1, Math.round(seconds)) + " s";
  const min = Math.round(seconds / 60);
  if (min < 60) return min + " min";
  const h = Math.floor(min / 60),
    m = min % 60;
  return h + " h" + (m ? ` ${m} min` : "");
}

export const elapsed = (p: { startedAt: string | null }, now = Date.now()) =>
  p.startedAt ? Math.max(0, (now - new Date(p.startedAt).getTime()) / 1000) : 0;

/** progress is how far a running pipeline is, against how long it usually
 * takes: at most 95 percent until it ends, null when that is not known. */
export function progress(p: Pipeline, now = Date.now()) {
  if (p.state !== "running" || !p.usual || !p.startedAt) return null;
  return Math.min(95, Math.round((elapsed(p, now) / p.usual) * 100));
}

/** progressText says the same in words. */
export function progressText(p: Pipeline, now = Date.now()) {
  if (!p.startedAt) return "Starting";
  const e = elapsed(p, now);
  if (!p.usual) return "Running for " + took(e);
  return e > p.usual
    ? `${took(e)}, longer than the usual ${took(p.usual)}`
    : `${took(e)} of about ${took(p.usual)}`;
}

/** bars are a project's last ten pipelines, oldest first, as tall as they
 * took long. */
export function bars(list: Pipeline[], now = Date.now()) {
  const last = list.slice(0, 10).reverse();
  const long = (p: Pipeline) => (unfinished(p) ? elapsed(p, now) : p.seconds);
  const most = Math.max(1, ...last.map(long));
  return last.map((p) => ({
    id: p.id,
    state: p.state,
    height: Math.max(20, Math.round((long(p) / most) * 100)),
    label: `#${p.number}, ${stateName[p.state]}`,
  }));
}

export const stateName: Record<State, string> = {
  running: "Running",
  queued: "Queued",
  waiting: "Needs Approval",
  failed: "Failed",
  passed: "Passed",
  canceled: "Canceled",
  skipped: "Skipped",
  pending: "Not Started",
};

/** usernames reads the names someone typed. */
export const usernames = (text: string) => [
  ...new Set(
    text
      .split(/[\s,]+/)
      .map((n) => n.replace(/^@/, ""))
      .filter(Boolean),
  ),
];

/** jobStages puts a pipeline's jobs under their stages. A workflow run's jobs
 * are stages of their own, so they make one list. */
export function jobStages(jobs: Job[]) {
  const names = [...new Set(jobs.map((j) => j.stage))];
  if (names.length === jobs.length) return [{ name: "", jobs }];
  return names.map((name) => ({
    name,
    jobs: jobs.filter((j) => j.stage === name),
  }));
}
