import { assert, test } from "../observe/lib/testing";
import {
  attempts,
  audienceLabel,
  reachText,
  recipientCount,
  stepTag,
  dayList,
  deliveryState,
  draftOf,
  duration,
  emptyMatch,
  matchExtras,
  matchTypes,
  moveItem,
  newStep,
  newStepId,
  recipients,
  routeState,
  splitTypes,
  stepChip,
  stepSummary,
  flowExecution,
  decisionTone,
  type Route,
  routesTaking,
  traceParts,
  typeMatches,
  type ChannelDelivery,
  type TraceEntry,
} from "./routesModel";

function route(over: Partial<Route>): Route {
  return {
    id: "r",
    name: "R",
    description: "",
    enabled: true,
    priority: 10,
    stop: false,
    match: emptyMatch(),
    steps: [],
    version: 1,
    createdAt: "",
    updatedAt: "",
    deletedAt: null,
    sent7d: 0,
    channels: {},
    ...over,
  };
}

test("duration says seconds in the largest whole units", () => {
  assert.equal(duration(30), "30 s");
  assert.equal(duration(300), "5 min");
  assert.equal(duration(5400), "1 h 30 min");
  assert.equal(duration(86400), "24 h");
});

test("step chips read as the Routes list shows them", () => {
  assert.equal(
    stepChip({ id: "a", kind: "delay", seconds: 300 }),
    "Delay 5 min",
  );
  assert.equal(
    stepChip({ id: "b", kind: "throttle", limit: 5, windowSeconds: 3600 }),
    "Throttle 5 per hour",
  );
  assert.equal(stepChip({ id: "c", kind: "quiet_hours" }), "Quiet Hours");
  assert.equal(stepChip({ id: "d", kind: "send" }), "Send");
});

test("a Send step names its Channels and missing ones", () => {
  const text = stepSummary(
    { id: "s", kind: "send", channels: ["1", "2"] },
    { "1": { name: "#ci", kind: "discord" } },
  );
  assert.equal(
    text,
    "#ci (Discord), a Channel that no longer exists · Each Channel's template",
  );
  assert.equal(
    stepSummary({ id: "s", kind: "send", channels: [] }, {}),
    "No Channels or audiences yet.",
  );
  assert.equal(
    stepSummary(
      { id: "s", kind: "send", channels: ["1"], audiences: ["a", "b", "c"] },
      { "1": { name: "#security", kind: "discord" } },
      {
        a: { name: "Platform", kind: "oncall", trashed: false },
        b: { name: "Admins", kind: "group", trashed: true },
      },
    ),
    "#security (Discord) · On Call · Platform, Group · Admins (in Trash), an audience that no longer exists through their preferred contact methods · Each Channel's template",
  );
  assert.equal(stepTag({ id: "s", kind: "send", required: true }), "Required");
});

test("audiences read by kind and how many they reach", () => {
  assert.equal(
    audienceLabel({ name: "Platform", kind: "oncall" }),
    "On Call · Platform",
  );
  assert.equal(reachText({ kind: "oncall", reaches: 1 }), "1 now");
  assert.equal(reachText({ kind: "group", reaches: 1 }), "1 person");
  assert.equal(reachText({ kind: "resource", reaches: 4 }), "4 people");
  assert.equal(reachText({ kind: "list", reaches: 212 }), "212 subscribers");
  assert.equal(reachText({ kind: "list" }), "");
});

test("weekday lists are said briefly", () => {
  assert.equal(dayList([0, 1, 2, 3, 4, 5, 6]), "every day");
  assert.equal(dayList([5, 1, 2, 3, 4]), "weekdays");
  assert.equal(dayList([0, 6]), "weekends");
  assert.equal(dayList([1, 3]), "Mon, Wed");
});

test("matches say every type when none are listed", () => {
  assert.deepEqual(matchTypes(emptyMatch()), ["Every type"]);
  const m = { ...emptyMatch(), sources: ["g"], minLevel: "warning" as const };
  assert.equal(matchExtras(m, { g: "GitLab" }), "GitLab · warning+");
});

test("recipients are the route's Channels and audiences, once each", () => {
  const r = route({
    steps: [
      { id: "a", kind: "send", channels: ["1", "2"], audiences: ["x"] },
      { id: "b", kind: "send", channels: ["1"], audiences: ["x", "y"] },
    ],
    channels: { "1": { name: "#ci", kind: "discord" } },
    audiences: { x: { name: "Admins", kind: "group", trashed: false } },
  });
  const to = recipients(r);
  assert.deepEqual(to, {
    channels: ["#ci", "Missing Channel"],
    audiences: ["Group · Admins", "Missing Audience"],
  });
  assert.equal(recipientCount(to), "2 Channels · 2 audiences");
  assert.equal(
    recipientCount({ channels: ["#ci"], audiences: [] }),
    "1 Channel",
  );
  assert.equal(
    recipientCount({ channels: [], audiences: ["a"] }),
    "1 audience",
  );
});

test("route state reads On, Off or In Trash", () => {
  assert.equal(routeState(route({})), "On");
  assert.equal(routeState(route({ enabled: false })), "Off");
  assert.equal(
    routeState(route({ deletedAt: "2026-11-15T00:00:00Z" })),
    "In Trash",
  );
});

test("moveItem stays within the list", () => {
  assert.deepEqual(moveItem([1, 2, 3], 0, 1), [2, 1, 3]);
  assert.deepEqual(moveItem([1, 2, 3], 2, -2), [3, 1, 2]);
  assert.deepEqual(moveItem([1, 2, 3], 0, -1), [1, 2, 3]);
});

test("new steps start with settings Core accepts", () => {
  const d = newStep("delay", "x");
  assert.equal(d.seconds, 300);
  assert.equal(d.cancelIfResolved, true);
  const q = newStep("quiet_hours", "y", "Europe/Amsterdam");
  assert.equal(q.timezone, "Europe/Amsterdam");
  assert.equal(q.start !== q.end, true);
  const id = newStepId(["abc"]);
  assert.equal(id.length, 8);
});

test("a draft compares equal to the route it came from", () => {
  const r = route({ match: { ...emptyMatch(), types: ["alert.*"] } });
  assert.equal(JSON.stringify(draftOf(r)), JSON.stringify(draftOf(r)));
  assert.equal(draftOf(null).name, "");
});

test("splitTypes reads commas and spaces", () => {
  assert.deepEqual(splitTypes(" gitlab.*, alert.backup  x "), [
    "gitlab.*",
    "alert.backup",
    "x",
  ]);
});

test("deliveries read as on the Deliveries page", () => {
  const t = () => "14:06";
  assert.equal(
    deliveryState({ state: "failed", nextAttempt: "2026-11-15T14:06:00Z" }, t)
      .text,
    "Retrying, next at 14:06",
  );
  assert.equal(
    deliveryState({ state: "exhausted", nextAttempt: null }, t).text,
    "Given Up",
  );
  assert.equal(
    deliveryState({ state: "pending", nextAttempt: null }, t).text,
    "Waiting",
  );
  assert.equal(
    attempts({ state: "failed", attempts: 3, maxAttempts: 8 }),
    "3 of 8",
  );
  assert.equal(attempts({ state: "sent", attempts: 1, maxAttempts: 8 }), "1");
});

test("Run Flow step: tag, summary, new step and execution link", () => {
  const s = newStep("run_flow", "a");
  assert.equal(s.flowId, "");
  assert.equal(stepTag(s), "No Flow");
  assert.equal(stepSummary(s, {}), "No Flow chosen yet.");
  const f = { ...s, flowId: "f1" };
  assert.equal(stepTag(f, {}, { f1: "Open Ticket" }), "Open Ticket");
  assert.equal(stepTag(f, {}, {}), "Missing Flow");
  assert.equal(stepChip(f), "Run Flow");
  assert.equal(
    stepSummary(f, {}, {}, "kyle"),
    "Start the Flow with the event as its input, as kyle.",
  );
  const job = "0cbc88dd-1111-4222-8333-444455556666";
  assert.equal(
    flowExecution({
      kind: "run_flow",
      decision: "ran-flow",
      detail: "Started Open Ticket (execution " + job + ")",
    }),
    job,
  );
  assert.equal(
    flowExecution({ kind: "run_flow", decision: "failed", detail: "x" }),
    "",
  );
  assert.equal(decisionTone("ran-flow"), "good");
});

test("a route's types take an event type as Core matches them", () => {
  assert.ok(typeMatches("gitlab.*", "gitlab.pipeline.failed"));
  assert.ok(typeMatches("alert.backup_?un", "alert.backup_run"));
  assert.ok(typeMatches("job.[fs]*", "job.failed"));
  assert.ok(!typeMatches("job.[^f]*", "job.failed"));
  assert.ok(!typeMatches("job.failed", "jobxfailed"));
  assert.ok(!typeMatches("job.[f", "job.f"));
});

test("an event type lists the routes that take it", () => {
  const route = (id: string, match = {}, deletedAt: string | null = null) =>
    ({ id, deletedAt, match: { ...emptyMatch(), ...match } }) as Route;
  const routes = [
    route("all"),
    route("glob", { types: ["job.*"] }),
    route("other", { types: ["stack.*"] }),
    route("source", { sources: ["shop"] }),
    route("trash", {}, "2026-01-01T00:00:00Z"),
  ];
  const ids = (origin: "core" | "learned", key: string) =>
    routesTaking({ key, origin, sourceId: "wmi" }, routes).map((r) => r.id);
  assert.deepEqual(ids("core", "job.failed"), ["all", "glob"]);
  // Another source may send a learned type too, so that route stays.
  assert.deepEqual(ids("learned", "shop.order"), ["all", "source"]);
});

test("a trace gathers each Send step with its deliveries", () => {
  const entry = (
    kind: string,
    decision: string,
    detail: string,
    stepId?: string,
  ): TraceEntry => ({ at: "", kind, decision, detail, stepId });
  const delivery = (id: number, stepId: string, channel: string) =>
    ({ id, stepId, channel }) as ChannelDelivery;
  const parts = traceParts(
    {
      trace: [
        entry("match", "matched", "job.*"),
        entry("filter", "passed", "It was true", "a"),
        entry(
          "send",
          "templated",
          "Used the job.* email template for email",
          "b",
        ),
        entry("send", "sent", "Queued for Team Mail", "b"),
        entry("send", "sent", "Sent to ada · Inbox", "b"),
        entry("send", "suppressed", "sam gets critical and above", "b"),
      ],
    },
    [delivery(1, "b", "Team Mail"), delivery(2, "c", "Chat")],
  );
  assert.equal(parts.length, 3);
  const send = parts[1];
  if (send.kind !== "send") throw new Error("not a Send step");
  assert.deepEqual(send.send.templates, [
    "Used the job.* email template for email",
  ]);
  assert.deepEqual(
    send.send.deliveries.map((d) => d.id),
    [1],
  );
  assert.deepEqual(
    send.send.others.map((t) => t.detail),
    ["Sent to ada · Inbox", "sam gets critical and above"],
  );
  assert.ok(parts[2].kind === "send" && parts[2].send.stepId === "c");
});
