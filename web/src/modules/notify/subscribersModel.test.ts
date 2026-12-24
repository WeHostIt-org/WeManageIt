import { assert, test } from "../observe/lib/testing";
import { newStep } from "./routesModel";
import {
  audienceProblem,
  contactsText,
  deliveryTone,
  followsText,
  matches,
  reachesText,
  refFor,
  settingsProblem,
  subscriberKind,
  subscriberState,
  usedBy,
  type NotifySettings,
  type Subscriber,
  type SubscriberSummary,
  recipientNow,
  type Recipient,
} from "./subscribersModel";

const sub = (p: Partial<Subscriber>): Subscriber => ({
  id: "s1",
  kind: "external",
  name: "Acme Ltd",
  reference: "CUST-0042",
  locale: "",
  timezone: "",
  version: 1,
  createdAt: "2026-11-01T00:00:00Z",
  updatedAt: "2026-11-01T00:00:00Z",
  deletedAt: null,
  ...p,
});
const sum = (p: Partial<SubscriberSummary>): SubscriberSummary => ({
  contacts: [],
  unsubscribed: 0,
  quietHours: "",
  mutedUntil: null,
  audiences: [],
  reachable: true,
  ...p,
});
const now = new Date("2026-11-16T12:00:00Z");
const t = (at: string) => at.slice(11, 16);

test("a subscriber's state reads Trash, Muted, Unreachable, then Receiving", () => {
  assert.deepEqual(
    subscriberState(
      sub({ deletedAt: "2026-11-02T00:00:00Z" }),
      sum({}),
      t,
      now,
    ),
    { text: "In Trash", tone: "unknown" },
  );
  assert.equal(
    subscriberState(
      sub({}),
      sum({ mutedUntil: "2026-11-16T18:00:00Z" }),
      t,
      now,
    ).text,
    "Muted Until 18:00",
  );
  assert.equal(
    subscriberState(
      sub({}),
      sum({ mutedUntil: "2026-11-16T08:00:00Z", reachable: false }),
      t,
      now,
    ).text,
    "Unreachable",
  );
  assert.equal(subscriberState(sub({}), sum({}), t, now).text, "Receiving");
  assert.equal(subscriberState(sub({}), undefined, t, now).text, "Receiving");
});

test("contacts name verified kinds once, and unsubscribes", () => {
  assert.equal(
    contactsText(sub({}), sum({ contacts: ["email", "sms", "email"] })),
    "Email · SMS",
  );
  assert.equal(contactsText(sub({ kind: "user" }), sum({})), "Inbox only");
  assert.equal(
    contactsText(sub({}), sum({ unsubscribed: 1 })),
    "None verified (1 unsubscribed)",
  );
  assert.equal(subscriberKind({ kind: "user" }), "Person");
  assert.equal(subscriberKind({ kind: "external" }), "External");
});

test("the People filters match kind, name and reference", () => {
  assert.ok(matches(sub({}), "cust-00", ""));
  assert.ok(matches(sub({}), " acme ", "external"));
  assert.ok(!matches(sub({}), "", "user"));
  assert.ok(!matches(sub({}), "globex", ""));
});

test("audiences say what they follow, reach and who uses them", () => {
  assert.equal(followsText({ kind: "list" }), "Hand-made");
  assert.equal(followsText({ kind: "group", follows: "SRE" }), "Group SRE");
  assert.equal(
    followsText({ kind: "oncall", follows: "Primary" }),
    "Schedule Primary",
  );
  assert.equal(
    followsText({ kind: "resource", follows: "Server web-1" }),
    "Server web-1",
  );
  assert.equal(reachesText({ kind: "list", reaches: 1 }), "1 subscriber");
  assert.equal(reachesText({ kind: "group", reaches: 4 }), "4 people");
  assert.equal(reachesText({ kind: "oncall", reaches: 1 }), "1 now");
  const routes = [
    {
      id: "r1",
      name: "Customers",
      deletedAt: null,
      steps: [{ kind: "send", audiences: ["a1"] }],
    },
    {
      id: "r2",
      name: "Old",
      deletedAt: "2026-11-01T00:00:00Z",
      steps: [{ kind: "send", audiences: ["a1"] }],
    },
    { id: "r3", name: "Ops", deletedAt: null, steps: [{ kind: "send" }] },
  ];
  assert.deepEqual(
    usedBy("a1", routes).map((r) => r.id),
    ["r1"],
  );
});

test("the audience form names what is missing and keeps the kind's ref", () => {
  assert.equal(
    audienceProblem({ name: " ", kind: "list", ref: {} }),
    "Give the audience a name.",
  );
  assert.equal(
    audienceProblem({ name: "SRE", kind: "group", ref: {} }),
    "Choose a group.",
  );
  assert.equal(
    audienceProblem({
      name: "Web",
      kind: "resource",
      ref: { resourceKind: "server", resourceId: " " },
    }),
    "Choose a resource kind and name the resource.",
  );
  assert.equal(audienceProblem({ name: "Cust", kind: "list", ref: {} }), "");
  assert.deepEqual(refFor("oncall", { groupId: "g", scheduleId: "s" }), {
    scheduleId: "s",
  });
  assert.deepEqual(
    refFor("resource", {
      groupId: "g",
      resourceKind: "server",
      resourceId: " w1 ",
    }),
    { resourceKind: "server", resourceId: "w1" },
  );
  assert.deepEqual(refFor("list", { groupId: "g" }), {});
  assert.equal(deliveryTone("sent"), "good");
  assert.equal(deliveryTone("exhausted"), "bad");
  assert.equal(deliveryTone("pending"), "neutral");
});

test("settings stay within the ranges the server checks", () => {
  const ok: NotifySettings = {
    eventDays: 30,
    messageDays: 7,
    deliveryDays: 90,
    digestSeconds: 3600,
    dailyDigestAt: "08:00",
    sourceRatePerMin: 60,
    senderName: "Example Shop Notifications",
    version: 1,
  };
  assert.equal(settingsProblem(ok), "");
  assert.match(settingsProblem({ ...ok, eventDays: 6 }), /7 to 90/);
  assert.match(settingsProblem({ ...ok, messageDays: 31 }), /1 to 30/);
  assert.match(settingsProblem({ ...ok, deliveryDays: 29 }), /30 to 365/);
  assert.match(settingsProblem({ ...ok, dailyDigestAt: "24:00" }), /HH:MM/);
  assert.match(settingsProblem({ ...ok, sourceRatePerMin: 0 }), /1 to 6000/);
  assert.match(
    settingsProblem({ ...ok, senderName: "Evil <x@y>" }),
    /sender name/,
  );
});

test("a new Digest step takes its window from the settings", () => {
  const s = newStep("digest", "d1", "UTC", 900);
  assert.equal(s.windowSeconds, 900);
  assert.equal(newStep("digest", "d2").windowSeconds, 3600);
});

test("a recipient's state now", () => {
  const r: Recipient = {
    subscriberId: "1",
    kind: "external",
    name: "Example",
    minLevel: "info",
    inbox: false,
    contacts: [{ kind: "email", label: "Email", off: "" }],
    quietHours: null,
    quietUntil: null,
    mutedUntil: null,
    exceptions: 0,
  };
  const now = (more: Partial<Recipient>) =>
    recipientNow({ ...r, ...more }, (at) => at).text;
  assert.equal(now({}), "Receiving");
  assert.equal(now({ quietUntil: "07:00" }), "Quiet Until 07:00");
  assert.equal(now({ quietUntil: "7", mutedUntil: "9" }), "Muted Until 9");
  assert.equal(now({ contacts: [] }), "Unreachable");
  assert.equal(now({ contacts: [], inbox: true }), "Receiving");
});
