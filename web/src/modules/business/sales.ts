// What Business works out about deals and follow-ups: the forecast by month,
// how follow-ups are grouped, and the Flow a playbook is.
import { formatDate } from "../../lib/datetime";
import type { RuleGraph } from "../work/rules";
import { worth, type Chances, type Deal, type FollowUp } from "./model";

/** chanceOf is how likely a deal is to be agreed, in percent. */
export const chanceOf = (d: Pick<Deal, "stage">, chances: Chances) =>
  d.stage === "lost" ? 0 : chances[d.stage];

export type ForecastRow = {
  /** month is 2027-01; "past" when its day has gone by, "" without one. */
  month: string;
  deals: Deal[];
  /** Whole cents: what it brings each month and once if every deal is
   * agreed, and the share of it to expect. */
  monthly: bigint;
  once: bigint;
  expected: bigint;
  expectedOnce: bigint;
};

/** forecast adds up the deals by the month each may be agreed. */
export function forecast(
  deals: Deal[],
  chances: Chances,
  today: string,
): ForecastRow[] {
  const rows = new Map<string, Deal[]>();
  for (const d of deals) {
    if (d.stage === "lost") continue;
    const month = !d.expectedOn
      ? ""
      : d.expectedOn < today && d.stage !== "agreed"
        ? "past"
        : d.expectedOn.slice(0, 7);
    rows.set(month, [...(rows.get(month) ?? []), d]);
  }
  const at = (m: string) => (m === "past" ? "0" : m || "9");
  return [...rows]
    .sort(([a], [b]) => (at(a) < at(b) ? -1 : 1))
    .map(([month, list]) => {
      const row = { month, deals: list, ...worth(list) };
      let expected = 0n,
        expectedOnce = 0n;
      for (const d of list) {
        const w = worth([d]),
          chance = BigInt(chanceOf(d, chances));
        expected += w.monthly * chance;
        expectedOnce += w.once * chance;
      }
      return {
        ...row,
        expected: (expected + 50n) / 100n,
        expectedOnce: (expectedOnce + 50n) / 100n,
      };
    });
}

export const monthName = (month: string) =>
  month === "past"
    ? "Past Its Day"
    : month
      ? formatDate(month + "-01T00:00:00Z", {
          month: "long",
          year: "numeric",
          timeZone: "UTC",
        })
      : "No Day Yet";

/** localDay is the day a moment falls on here, as 2027-01-31. */
export const localDay = (at: Date) =>
  [
    at.getFullYear(),
    String(at.getMonth() + 1).padStart(2, "0"),
    String(at.getDate()).padStart(2, "0"),
  ].join("-");

/** localTime is a moment as a datetime-local field writes it. */
export const localTime = (at: Date) =>
  `${localDay(at)}T${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`;

export type Remind = "none" | "soon" | "morning" | "keep";
/** remindAt is when to remind of something: 15 minutes before, at 8 the
 * morning before, or not at all. */
export function remindAt(at: Date, remind: Remind): string | null {
  if (remind === "none") return null;
  if (remind === "soon") return new Date(at.getTime() - 900_000).toISOString();
  const day = new Date(at);
  day.setDate(day.getDate() - 1);
  day.setHours(8, 0, 0, 0);
  return day.toISOString();
}

export const followUpGroups = [
  "Overdue",
  "Today",
  "Next 7 Days",
  "Later",
] as const;

/** dayOf is a follow-up's day. Someone may have moved its due date in Work,
 * which counts then. */
export const dayOf = (f: Pick<FollowUp, "at" | "day">) =>
  f.day || localDay(new Date(f.at));

export function groupOf(
  f: Pick<FollowUp, "at" | "day">,
  now: Date,
): (typeof followUpGroups)[number] {
  const day = dayOf(f),
    today = localDay(now),
    week = new Date(now);
  week.setDate(week.getDate() + 7);
  return day < today
    ? "Overdue"
    : day === today
      ? "Today"
      : day <= localDay(week)
        ? "Next 7 Days"
        : "Later";
}

export const playbookEvents: Record<string, string> = {
  "business.customer.added": "Someone Becomes a Customer",
  "business.health.dropped": "Health Drops Below 60",
  "business.customer.no_contact": "No Contact in 90 Days",
  "business.playbook.started": "Someone Starts It",
};

/** A step of a playbook: a task, and in how many days it is due. */
export type PlaybookStep = { summary: string; days: number };
export type PlaybookDraft = {
  name: string;
  about: string;
  event: string;
  /** task is what the steps belong to. {company} is the customer's name. */
  task: string;
  steps: PlaybookStep[];
};

/** readyPlaybooks are those to turn on. */
export const readyPlaybooks: readonly PlaybookDraft[] = [
  {
    name: "Health Drops Below 60",
    about: "Opens a call task and a plan for whoever looks after them.",
    event: "business.health.dropped",
    task: "Win back {company}",
    steps: [
      { summary: "Call {company} and ask what went wrong", days: 1 },
      { summary: "Write a plan for {company}", days: 3 },
      { summary: "Check the health of {company} again", days: 14 },
    ],
  },
  {
    name: "New Customer",
    about: "Creates the tasks that every new customer needs.",
    event: "business.customer.added",
    task: "Welcome {company}",
    steps: [
      { summary: "Have a first call with {company}", days: 1 },
      { summary: "Add the contacts of {company}", days: 2 },
      { summary: "Link the servers and monitors of {company}", days: 3 },
      { summary: "Give {company} access to support", days: 5 },
      { summary: "Ask {company} how it is going", days: 14 },
    ],
  },
  {
    name: "No Contact in 90 Days",
    about: "Reminds whoever looks after them to get in touch.",
    event: "business.customer.no_contact",
    task: "Get back in touch with {company}",
    steps: [
      { summary: "Call or write to {company}", days: 3 },
      { summary: "Log what {company} said", days: 7 },
    ],
  },
];

/** playbookLabel marks the tasks of playbooks in Work. */
export const playbookLabel = "playbook";

/** playbookGraph is the Flow of a playbook: a task for whoever looks after
 * the customer, with a sub-task for each step. */
export function playbookGraph(p: PlaybookDraft, project: string): RuleGraph {
  const from = (field: string) => `{{ $('When').item.json.${field} }}`,
    text = (s: string) =>
      // Braces of someone's own would start an expression.
      s
        .replaceAll("{company}", "\u0000")
        .replace(/[{}]/g, "")
        .replaceAll("\u0000", from("company"));
  const node = (
    i: number,
    id: string,
    name: string,
    type: string,
    parameters: Record<string, unknown>,
  ) => ({
    id,
    name,
    type,
    typeVersion: 1,
    position: [i * 260, 0] as [number, number],
    parameters,
    settings: {},
  });
  const task = {
    operation: "create",
    project,
    assignee: from("ownerId"),
    labels: [playbookLabel],
  };
  const last = Math.max(0, ...p.steps.map((s) => s.days));
  const nodes = [
    node(0, "when", "When", "trigger.wmi", {
      events: [...new Set([p.event, "business.playbook.started"])],
    }),
    node(1, "plan", "Plan", "wmi.work", {
      ...task,
      type: "Task",
      summary: text(p.task),
      description: text(p.about),
      due: "+" + last,
    }),
    ...p.steps.map((s, i) =>
      node(i + 2, "step_" + (i + 1), "Step " + (i + 1), "wmi.work", {
        ...task,
        type: "Sub-task",
        parent: "{{ $('Plan').item.json.key }}",
        summary: text(s.summary),
        due: "+" + s.days,
      }),
    ),
  ];
  return {
    nodes,
    edges: nodes.slice(1).map((n, i) => ({
      id: "e" + (i + 1),
      source: nodes[i].id,
      target: n.id,
    })),
    settings: {},
  };
}
