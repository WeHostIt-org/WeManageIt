// Automation rules (docs/WORK.md): when something happens, if the issue
// fits, then do this. A rule is a Flow. toGraph writes the Flow a rule is;
// fromGraph reads a rule back, or answers null when the Flow does more than
// the rule builder can say, and is then edited in Flows.

export type Condition = {
  field:
    | "type"
    | "priority"
    | "status"
    | "labels"
    | "components"
    | "assignee"
    | "reporter";
  not: boolean;
  /** A name; a person's ID for assignee and reporter, empty for nobody. */
  value: string;
};

export type RuleAction =
  | { do: "transition"; to: string; comment: string }
  | { do: "assign"; to: string }
  | { do: "priority"; value: string }
  | { do: "label"; value: string }
  | { do: "comment"; text: string }
  | {
      do: "create";
      project: string;
      type: string;
      summary: string;
      description: string;
    }
  | { do: "subtask"; type: string; summary: string }
  | {
      do: "alert";
      level: "info" | "warning" | "critical";
      title: string;
      message: string;
    }
  | { do: "request"; url: string };

export type Rule = {
  name: string;
  description: string;
  /** A project's key, or empty for every project its author may see. */
  project: string;
  when: string;
  /** For field_changed: which field, empty for any. */
  changed: string;
  /** For schedule: how often, and at what time in which zone. */
  every: "hours" | "days" | "weeks";
  time: string;
  zone: string;
  ifs: Condition[];
  /** A WQL query the issue must match; for schedule, the issues to act on. */
  wql: string;
  then: RuleAction[];
  on: boolean;
};

type Trigger = {
  id: string;
  label: string;
  group: string;
  events: string[];
  /** issue: the rule may change the issue it is about. */
  issue: boolean;
  /** facts: it has an issue's fields to test. */
  facts: boolean;
};

const issue = { group: "Issues", issue: true, facts: true };
const code = { group: "Development", issue: true, facts: true };

export const triggers: Trigger[] = [
  {
    id: "created",
    label: "Issue Created",
    events: ["work.issue.created"],
    ...issue,
  },
  {
    id: "field_changed",
    label: "Field Changed",
    events: ["work.issue.updated"],
    ...issue,
  },
  {
    id: "status",
    label: "Status Changed",
    events: ["work.issue.transitioned", "work.issue.resolved"],
    ...issue,
  },
  {
    id: "resolved",
    label: "Issue Resolved",
    events: ["work.issue.resolved"],
    ...issue,
  },
  {
    id: "commented",
    label: "Comment Added",
    events: ["work.issue.commented"],
    ...issue,
  },
  {
    id: "linked",
    label: "Issue Linked",
    events: ["work.issue.linked"],
    ...issue,
  },
  {
    id: "moved",
    label: "Issue Moved to Another Project",
    events: ["work.issue.moved"],
    ...issue,
  },
  {
    id: "deleted",
    label: "Issue Deleted",
    events: ["work.issue.deleted"],
    ...issue,
    issue: false,
  },
  {
    id: "logged",
    label: "Work Logged",
    events: ["work.issue.work_logged"],
    ...issue,
  },
  {
    id: "overdue",
    label: "Issue Overdue or Goal Missed",
    events: ["work.issue.sla_breached"],
    ...issue,
  },
  {
    id: "button",
    label: "Button on the Issue",
    events: ["work.issue.button"],
    ...issue,
  },
  {
    id: "schedule",
    label: "On a Schedule",
    group: "Schedule",
    events: [],
    issue: true,
    facts: false,
  },
  {
    id: "branch",
    label: "Branch Created",
    events: ["work.code.branch_created"],
    ...code,
  },
  {
    id: "commit",
    label: "Commit Pushed",
    events: ["work.code.commit_pushed"],
    ...code,
  },
  {
    id: "mr_opened",
    label: "Merge Request Opened",
    events: ["work.code.merge_request_opened"],
    ...code,
  },
  {
    id: "mr_merged",
    label: "Merge Request Merged",
    events: ["work.code.merge_request_merged"],
    ...code,
  },
  {
    id: "build_ok",
    label: "Build Succeeded",
    events: ["work.code.build_succeeded"],
    ...code,
  },
  {
    id: "build_failed",
    label: "Build Failed",
    events: ["work.code.build_failed"],
    ...code,
  },
  {
    id: "deployed",
    label: "Deployment Succeeded",
    events: ["work.code.deployment_succeeded"],
    ...code,
  },
  {
    id: "deploy_failed",
    label: "Deployment Failed",
    events: ["work.code.deployment_failed"],
    ...code,
  },
  {
    id: "sprint_started",
    label: "Sprint Started",
    group: "Sprints and Versions",
    events: ["work.sprint.started"],
    issue: false,
    facts: false,
  },
  {
    id: "sprint_ended",
    label: "Sprint Ended",
    group: "Sprints and Versions",
    events: ["work.sprint.ended"],
    issue: false,
    facts: false,
  },
  {
    id: "version_created",
    label: "Version Created",
    group: "Sprints and Versions",
    events: ["work.version.created"],
    issue: false,
    facts: false,
  },
  {
    id: "version_released",
    label: "Version Released",
    group: "Sprints and Versions",
    events: ["work.version.released"],
    issue: false,
    facts: false,
  },
];

export const triggerOf = (id: string) =>
  triggers.find((t) => t.id === id) ?? triggers[0];

/** eventLabel is a Work event as people read it. */
export const eventLabel = (event: string) =>
  event === "work.issue.updated"
    ? "Issue Updated"
    : event === "work.issue.transitioned"
      ? "Status Changed"
      : (triggers.find((t) => t.events.length === 1 && t.events[0] === event)
          ?.label ?? event);

/** changedFields are what Field Changed can wait for. */
export const changedFields: Record<string, string> = {
  summary: "Summary",
  description: "Description",
  type: "Issue Type",
  priority: "Priority",
  assignee: "Assignee",
  reporter: "Reporter",
  labels: "Labels",
  components: "Components",
  fixVersions: "Fix Versions",
  startDate: "Start Date",
  dueDate: "Due Date",
  parent: "Parent",
  storyPoints: "Story Points",
  flag: "Flag",
};

/** emptyRule is a new rule of a project, or of every project. */
export const emptyRule = (project = ""): Rule => ({
  name: "",
  description: "",
  project,
  when: "created",
  changed: "",
  every: "days",
  time: "08:00",
  zone: "UTC",
  ifs: [],
  wql: "",
  then: [],
  on: true,
});

/** actionsFor are the actions that make sense after a trigger. */
export const actionsFor = (when: string): RuleAction["do"][] =>
  triggerOf(when).issue
    ? [
        "transition",
        "assign",
        "priority",
        "label",
        "comment",
        "subtask",
        "create",
        "alert",
        "request",
      ]
    : ["create", "alert", "request"];

export const actionLabels: Record<RuleAction["do"], string> = {
  transition: "Move the Issue",
  assign: "Assign the Issue",
  priority: "Set the Priority",
  label: "Add a Label",
  comment: "Add a Comment",
  subtask: "Create a Sub-task",
  create: "Create an Issue",
  alert: "Send an Alert",
  request: "Send a Web Request",
};

/** newAction is an action with nothing filled in yet. */
export function newAction(kind: RuleAction["do"], project = ""): RuleAction {
  switch (kind) {
    case "transition":
      return { do: kind, to: "", comment: "" };
    case "assign":
      return { do: kind, to: "reporter" };
    case "priority":
      return { do: kind, value: "high" };
    case "label":
      return { do: kind, value: "" };
    case "comment":
      return { do: kind, text: "" };
    case "subtask":
      return { do: kind, type: "Sub-task", summary: "" };
    case "create":
      return { do: kind, project, type: "Task", summary: "", description: "" };
    case "alert":
      return { do: kind, level: "info", title: "", message: "" };
    case "request":
      return { do: kind, url: "" };
  }
}

/** placeholders are the words in braces a text may hold, such as {key}. */
export const placeholders = (when: string) => {
  const t = triggerOf(when);
  if (!t.issue && !t.facts) return ["name", "project"];
  const list = ["key", "summary", "status", "priority", "assignee", "project"];
  if (when !== "schedule") list.push("reporter", "actor");
  if (t.group === "Development") list.push("title", "url");
  return list;
};

// Issues found by a search carry other names than an event.
const found: Record<string, string> = {
  status: "statusName",
  assignee: "assigneeName",
  project: "projectKey",
  reporter: "reporterName",
};

const source = (when: string) => (when === "schedule" ? "Issues" : "When");
const value = (when: string, field: string) =>
  `$('${source(when)}').item.json.${(when === "schedule" && found[field]) || field}`;
const expr = (when: string, field: string) => `{{ ${value(when, field)} }}`;

/** fill puts expressions where a text names placeholders; unfill puts the
 * placeholders back. */
const fill = (when: string, text: string) =>
  placeholders(when).reduce(
    (s, p) => s.replaceAll(`{${p}}`, expr(when, p)),
    text,
  );
const unfill = (when: string, text: string) =>
  placeholders(when).reduce(
    (s, p) => s.replaceAll(expr(when, p), `{${p}}`),
    text,
  );

type Node = {
  id: string;
  name: string;
  type: string;
  typeVersion?: number;
  position: [number, number];
  parameters?: Record<string, unknown>;
  settings: { disabled?: boolean };
};
export type RuleGraph = {
  nodes: Node[];
  edges: { id: string; source: string; target: string }[];
  settings: Record<string, unknown>;
};

const people = { assignee: "assigneeId", reporter: "reporterId" } as const;
const lists = ["labels", "components"];

function test(c: Condition) {
  // Braces would end the expression around it.
  const v = JSON.stringify(c.value.replace(/[{}]/g, ""));
  if (lists.includes(c.field))
    return `${c.not ? "!" : ""}$json.${c.field}.includes(${v})`;
  const field = people[c.field as "assignee"] ?? c.field;
  return `$json.${field} ${c.not ? "!==" : "==="} ${v}`;
}

function untest(text: string): Condition | null {
  const list = /^(!?)\$json\.(labels|components)\.includes\((".*")\)$/.exec(
    text,
  );
  const one =
    /^\$json\.(type|priority|status|assigneeId|reporterId) (===|!==) (".*")$/.exec(
      text,
    );
  try {
    if (list)
      return {
        field: list[2] as Condition["field"],
        not: list[1] === "!",
        value: JSON.parse(list[3]) as string,
      };
    if (one)
      return {
        field: one[1].replace(/Id$/, "") as Condition["field"],
        not: one[2] === "!==",
        value: JSON.parse(one[3]) as string,
      };
  } catch {
    // Not one string: the whole condition is something else.
  }
  return null;
}

function step(r: Rule, a: RuleAction): [string, Record<string, unknown>] {
  const it = { issue: expr(r.when, "key") };
  const text = (s: string) => fill(r.when, s);
  switch (a.do) {
    case "transition":
      return [
        "wmi.work",
        {
          operation: "transition",
          ...it,
          transition: a.to,
          comment: text(a.comment),
        },
      ];
    case "assign":
      return [
        "wmi.work",
        {
          operation: "assign",
          ...it,
          assignee:
            a.to === "nobody"
              ? ""
              : a.to === "reporter"
                ? expr(r.when, "reporterId")
                : a.to,
        },
      ];
    case "priority":
      return ["wmi.work", { operation: "update", ...it, priority: a.value }];
    case "label":
      return [
        "wmi.work",
        {
          operation: "bulk",
          wql: `key = ${expr(r.when, "key")}`,
          labels: [a.value],
        },
      ];
    case "comment":
      return [
        "wmi.work",
        { operation: "comment", ...it, comment: text(a.text) },
      ];
    case "subtask":
      return [
        "wmi.work",
        {
          operation: "create",
          project: expr(r.when, "project"),
          type: a.type,
          parent: expr(r.when, "key"),
          summary: text(a.summary),
        },
      ];
    case "create":
      return [
        "wmi.work",
        {
          operation: "create",
          project: a.project,
          type: a.type,
          summary: text(a.summary),
          description: text(a.description),
        },
      ];
    case "alert":
      return [
        "wmi.alert",
        {
          mode: "notify",
          level: a.level,
          title: text(a.title),
          message: text(a.message),
        },
      ];
    case "request":
      return [
        "core.http",
        {
          method: "POST",
          url: a.url,
          bodyType: "json",
          json: `{{ $('${source(r.when)}').item.json }}`,
        },
      ];
  }
}

function unstep(r: Rule, n: Node): RuleAction | null {
  const p = n.parameters ?? {};
  const s = (k: string) => (typeof p[k] === "string" ? (p[k] as string) : "");
  const text = (k: string) => unfill(r.when, s(k));
  if (n.type === "wmi.alert")
    return {
      do: "alert",
      level: s("level") as "info",
      title: text("title"),
      message: text("message"),
    };
  if (n.type === "core.http") return { do: "request", url: s("url") };
  if (n.type !== "wmi.work") return null;
  switch (s("operation")) {
    case "transition":
      return {
        do: "transition",
        to: s("transition"),
        comment: text("comment"),
      };
    case "assign": {
      const to = s("assignee");
      return {
        do: "assign",
        to:
          to === ""
            ? "nobody"
            : to === expr(r.when, "reporterId")
              ? "reporter"
              : to,
      };
    }
    case "update":
      return { do: "priority", value: s("priority") };
    case "bulk":
      return {
        do: "label",
        value: String((p.labels as string[] | undefined)?.[0] ?? ""),
      };
    case "comment":
      return { do: "comment", text: text("comment") };
    case "create":
      return p.parent
        ? { do: "subtask", type: s("type"), summary: text("summary") }
        : {
            do: "create",
            project: s("project"),
            type: s("type"),
            summary: text("summary"),
            description: text("description"),
          };
  }
  return null;
}

/** toGraph is the Flow a rule is: its trigger, a search when it has a query,
 * and its actions in a row. */
export function toGraph(r: Rule): RuleGraph {
  const t = triggerOf(r.when);
  const nodes: Node[] = [];
  const add = (
    id: string,
    name: string,
    type: string,
    parameters: Record<string, unknown>,
  ) =>
    nodes.push({
      id,
      name,
      type,
      typeVersion: 1,
      position: [nodes.length * 260, 0],
      parameters,
      settings: {},
    });
  if (r.when === "schedule") {
    add("when", "When", "trigger.schedule", {
      repeat: "interval",
      interval: r.every,
      every: 1,
      ...(r.every === "hours" ? { minute: 0 } : { time: r.time }),
      ...(r.every === "weeks" ? { weekdays: ["mon"] } : {}),
      timezone: r.zone,
    });
    const wql = r.project ? `project = ${r.project} AND (${r.wql})` : r.wql;
    add("issues", "Issues", "wmi.work", {
      operation: "search",
      wql,
      limit: 200,
    });
  } else {
    const tests = [
      ...(r.when === "field_changed" && r.changed
        ? [`$json.changed.includes(${JSON.stringify(r.changed)})`]
        : []),
      ...(t.facts ? r.ifs.map(test) : []),
    ];
    add("when", "When", "trigger.wmi", {
      events: t.events,
      ...(r.project ? { match: { project: r.project } } : {}),
      ...(tests.length > 0 ? { condition: `{{ ${tests.join(" && ")} }}` } : {}),
    });
    if (t.facts && r.wql)
      add("issues", "Issues", "wmi.work", {
        operation: "search",
        wql: `key = {{ $json.key }} AND (${r.wql})`,
        limit: 1,
      });
  }
  if (!r.on) nodes[0].settings.disabled = true;
  r.then.forEach((a, i) => {
    const [type, parameters] = step(r, a);
    add(`then_${i + 1}`, `${i + 1}. ${actionLabels[a.do]}`, type, parameters);
  });
  return {
    nodes,
    edges: nodes.slice(1).map((n, i) => ({
      id: `e${i + 1}`,
      source: nodes[i].id,
      target: n.id,
    })),
    settings: {},
  };
}

/** plain is a graph without what the server adds or leaves out, to tell
 * whether two say the same. */
function plain(g: RuleGraph) {
  const tidy = (v: unknown): unknown =>
    Array.isArray(v)
      ? v.map(tidy)
      : v && typeof v === "object"
        ? Object.fromEntries(
            Object.entries(v)
              .filter(([, x]) => x !== undefined)
              .sort(([a], [b]) => (a < b ? -1 : 1))
              .map(([k, x]) => [k, tidy(x)]),
          )
        : v;
  return JSON.stringify([
    g.nodes.map((n) => [
      n.id,
      n.name,
      n.type,
      tidy(n.parameters ?? {}),
      tidy(n.settings ?? {}),
    ]),
    g.edges.map((e) => [e.source, e.target]),
    tidy(g.settings ?? {}),
  ]);
}

/** fromGraph reads a rule back from its Flow. */
export function fromGraph(
  name: string,
  description: string,
  g: RuleGraph,
): Rule | null {
  const [when, ...rest] = g.nodes;
  if (!when) return null;
  const p = when.parameters ?? {};
  const r = { ...emptyRule(), name, description, on: !when.settings?.disabled };
  if (when.type === "trigger.schedule") {
    r.when = "schedule";
    r.every = p.interval as Rule["every"];
    r.time = typeof p.time === "string" ? p.time : r.time;
    r.zone = String(p.timezone ?? "");
  } else {
    const events = JSON.stringify(p.events);
    const t = triggers.find(
      (x) => x.events.length > 0 && JSON.stringify(x.events) === events,
    );
    if (when.type !== "trigger.wmi" || !t) return null;
    r.when = t.id;
    r.project = String((p.match as { project?: string })?.project ?? "");
    const cond = /^\{\{ (.*) \}\}$/s.exec(String(p.condition ?? ""));
    if (cond)
      for (const part of cond[1].split(/ && (?=!?\$json\.)/)) {
        const field = /^\$json\.changed\.includes\("([^"]*)"\)$/.exec(part);
        const c = field ? null : untest(part);
        if (field) r.changed = field[1];
        else if (c) r.ifs.push(c);
        else return null;
      }
  }
  if (rest[0]?.id === "issues") {
    const wql = String(rest.shift()?.parameters?.wql ?? "");
    const scoped = /^project = (\S+) AND \((.*)\)$/s.exec(wql);
    if (r.when !== "schedule")
      r.wql =
        /^key = \{\{ \$json\.key \}\} AND \((.*)\)$/s.exec(wql)?.[1] ?? "";
    else if (scoped) [r.project, r.wql] = [scoped[1], scoped[2]];
    else r.wql = wql;
  }
  for (const n of rest) {
    const a = unstep(r, n);
    if (!a) return null;
    r.then.push(a);
  }
  // Written out again it must be the same Flow, or the builder would lose
  // what someone added in Flows.
  return plain(toGraph(r)) === plain(g) ? r : null;
}

/** ruleProblem is what a rule still needs, or empty. */
export function ruleProblem(r: Rule): string {
  if (!r.name.trim()) return "Name the rule.";
  if (r.when === "schedule" && !r.wql.trim())
    return "Say which issues the rule acts on.";
  if (
    r.when === "schedule" &&
    r.every !== "hours" &&
    !/^([01]\d|2[0-3]):[0-5]\d$/.test(r.time)
  )
    return "Say at what time it runs, such as 08:00.";
  for (const c of triggerOf(r.when).facts ? r.ifs : [])
    if (!c.value && c.field !== "assignee" && c.field !== "reporter")
      return "Choose a value for every condition.";
  if (r.then.length === 0) return "Add what the rule does.";
  const may = actionsFor(r.when);
  for (const a of r.then) {
    if (!may.includes(a.do))
      return `“${actionLabels[a.do]}” needs an issue, which this trigger does not have.`;
    const need = {
      transition: () => a.do === "transition" && a.to,
      assign: () => a.do === "assign" && a.to,
      priority: () => true,
      label: () => a.do === "label" && a.value,
      comment: () => a.do === "comment" && a.text,
      subtask: () => a.do === "subtask" && a.type && a.summary,
      create: () => a.do === "create" && a.project && a.type && a.summary,
      alert: () => a.do === "alert" && a.title,
      request: () => a.do === "request" && /^https?:\/\/\S+$/.test(a.url),
    }[a.do]();
    if (!need) return `Fill in “${actionLabels[a.do]}”.`;
  }
  return "";
}

type Ready = { about: string; group: string } & Partial<Rule> & {
    name: string;
  };

/** readyRules are rules to start from. */
export const readyRules: Ready[] = [
  {
    group: "Triage",
    name: "Assign New Bugs",
    about: "Gives every new bug to one person to look at first.",
    when: "created",
    ifs: [{ field: "type", not: false, value: "Bug" }],
    then: [{ do: "assign", to: "" }],
  },
  {
    group: "Triage",
    name: "Assign by Component",
    about: "Gives new issues of a component to the person who looks after it.",
    when: "created",
    ifs: [
      { field: "components", not: false, value: "" },
      { field: "assignee", not: false, value: "" },
    ],
    then: [{ do: "assign", to: "" }],
  },
  {
    group: "Triage",
    name: "Ask for Missing Details",
    about: "Comments on new bugs without a description.",
    when: "created",
    ifs: [{ field: "type", not: false, value: "Bug" }],
    wql: "description IS EMPTY",
    then: [
      {
        do: "comment",
        text: "Please say what you did, what happened and what you expected.",
      },
    ],
  },
  {
    group: "Triage",
    name: "Alert on Urgent Issues",
    about: "Sends an alert when an issue is given the highest priority.",
    when: "field_changed",
    changed: "priority",
    ifs: [{ field: "priority", not: false, value: "highest" }],
    then: [
      {
        do: "alert",
        level: "warning",
        title: "{key} is urgent",
        message: "{summary}",
      },
    ],
  },
  {
    group: "Keeping Up",
    name: "Close Stale Issues",
    about: "Every day, closes issues nobody changed for 90 days.",
    when: "schedule",
    wql: "statusCategory != Done AND updated < -90d",
    then: [
      {
        do: "transition",
        to: "Done",
        comment:
          "Closed after 90 days without changes. Reopen it if it still matters.",
      },
    ],
  },
  {
    group: "Keeping Up",
    name: "Remind About Issues Due Soon",
    about: "Every morning, comments on open issues due within two days.",
    when: "schedule",
    wql: "statusCategory != Done AND due >= 0d AND due <= 2d",
    then: [{ do: "comment", text: "This is due soon." }],
  },
  {
    group: "Keeping Up",
    name: "Raise Overdue Issues",
    about: "Raises the priority of an issue that passes its due date.",
    when: "overdue",
    then: [
      { do: "priority", value: "highest" },
      {
        do: "alert",
        level: "warning",
        title: "{key} is overdue",
        message: "{summary}",
      },
    ],
  },
  {
    group: "Keeping Up",
    name: "Label Comments on Finished Work",
    about: "Marks issues that were commented on after they were done.",
    when: "commented",
    wql: "statusCategory = Done",
    then: [{ do: "label", value: "follow-up" }],
  },
  {
    group: "Breaking Down Work",
    name: "Sub-tasks for New Stories",
    about: "Adds the sub-tasks every story needs.",
    when: "created",
    ifs: [{ field: "type", not: false, value: "Story" }],
    then: [
      { do: "subtask", type: "Sub-task", summary: "Review {key}" },
      { do: "subtask", type: "Sub-task", summary: "Document {key}" },
    ],
  },
  {
    group: "Breaking Down Work",
    name: "Follow-up Issue When Done",
    about: "Creates an issue to check the result once an epic is resolved.",
    when: "resolved",
    ifs: [{ field: "type", not: false, value: "Epic" }],
    then: [
      {
        do: "create",
        project: "",
        type: "Task",
        summary: "Check the result of {key}",
        description: "{summary}",
      },
    ],
  },
  {
    group: "Code",
    name: "Start Work When a Branch Is Made",
    about: "Moves the issue a new branch names to In Progress.",
    when: "branch",
    then: [{ do: "transition", to: "In Progress", comment: "" }],
  },
  {
    group: "Code",
    name: "Close When Merged",
    about: "Moves the issue a merged request names to Done.",
    when: "mr_merged",
    then: [{ do: "transition", to: "Done", comment: "Merged: {title}" }],
  },
  {
    group: "Code",
    name: "Tell About Failed Builds",
    about: "Comments on the issue whose build failed, and sends an alert.",
    when: "build_failed",
    then: [
      { do: "comment", text: "The build failed: {url}" },
      {
        do: "alert",
        level: "warning",
        title: "Build failed for {key}",
        message: "{title}",
      },
    ],
  },
  {
    group: "Code",
    name: "Say What Was Deployed",
    about: "Comments on each issue a deployment brought live.",
    when: "deployed",
    then: [{ do: "comment", text: "{title}" }],
  },
  {
    group: "Planning",
    name: "Announce a Sprint",
    about: "Sends an alert when a sprint starts.",
    when: "sprint_started",
    then: [
      {
        do: "alert",
        level: "info",
        title: "{name} has started",
        message: "Project {project}",
      },
    ],
  },
  {
    group: "Planning",
    name: "Release Notes Reminder",
    about: "Creates a task to write the notes when a version is released.",
    when: "version_released",
    then: [
      {
        do: "create",
        project: "",
        type: "Task",
        summary: "Write the release notes of {name}",
        description: "",
      },
    ],
  },
  {
    group: "Buttons",
    name: "Escalate",
    about: "A button on the issue that raises it and tells people.",
    when: "button",
    then: [
      { do: "priority", value: "highest" },
      {
        do: "alert",
        level: "critical",
        title: "{actor} escalated {key}",
        message: "{summary}",
      },
    ],
  },
  {
    group: "Buttons",
    name: "Hand Back to the Reporter",
    about: "A button that assigns the issue to who raised it.",
    when: "button",
    then: [
      { do: "assign", to: "reporter" },
      { do: "comment", text: "Handed back to {reporter} by {actor}." },
    ],
  },
];

/** startFrom is a ready-made rule for a project. */
export const startFrom = (x: Ready, project: string, zone: string): Rule => {
  const { about, group: _, ...given } = x;
  return {
    ...emptyRule(project),
    zone,
    ...structuredClone(given),
    description: about,
    then: structuredClone(given.then ?? []).map((a) =>
      a.do === "create" && !a.project ? { ...a, project } : a,
    ),
  };
};
