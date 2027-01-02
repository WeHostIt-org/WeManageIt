import { assert, test } from "../observe/lib/testing";
import {
  classes,
  conflictWords,
  describeScope,
  emptyScope,
  feedAddress,
  feedKinds,
  isChangeRefusal,
  items,
  overlaps,
  range,
  step,
  type Calendar,
  quietBars,
} from "./model";

test("views start on Monday", () => {
  // Wednesday 11 November 2026.
  const day = new Date(2026, 10, 11, 15);
  const week = range("week", day, 1);
  assert.deepEqual(week.from, new Date(2026, 10, 9));
  assert.deepEqual(week.to, new Date(2026, 10, 16));
  const month = range("month", day, 1);
  assert.deepEqual(month.from, new Date(2026, 9, 26));
  assert.equal(
    Math.round((month.to.getTime() - month.from.getTime()) / 864e5),
    42,
  );
  assert.deepEqual(range("day", day, 1), {
    from: new Date(2026, 10, 11),
    to: new Date(2026, 10, 12),
  });
  assert.deepEqual(step("month", day, 1), new Date(2026, 11, 1));
  assert.deepEqual(step("week", day, -1), new Date(2026, 10, 4));
});

test("views follow the first day of the week", () => {
  // Wednesday 11 November 2026: Sunday the 8th, Saturday the 7th.
  const day = new Date(2026, 10, 11, 15);
  assert.deepEqual(range("week", day, 0).from, new Date(2026, 10, 8));
  assert.deepEqual(range("week", day, 6).from, new Date(2026, 10, 7));
  // 1 November 2026 is a Sunday: a Sunday month starts on it.
  assert.deepEqual(range("month", day, 0).from, new Date(2026, 10, 1));
});

test("overlaps finds windows touching a day", () => {
  const day = new Date(2026, 10, 11);
  const at = (h: number) => new Date(2026, 10, 11, h).toISOString();
  assert.equal(overlaps(day, at(-2), at(1)), true);
  assert.equal(overlaps(day, at(23), at(30)), true);
  assert.equal(overlaps(day, at(-5), at(0)), false);
  assert.equal(overlaps(day, at(24), at(26)), false);
});

test("describeScope names Servers and Stacks", () => {
  assert.equal(
    describeScope({ ...emptyScope(), everything: true }),
    "Everything",
  );
  assert.equal(
    describeScope(
      { ...emptyScope(), servers: ["a"], environments: ["prod"] },
      { a: "web-1" },
    ),
    "Server web-1; environment prod",
  );
  assert.equal(
    describeScope({ ...emptyScope(), stacks: ["1", "2", "3", "4", "5"] }),
    "Stacks 1, 2, 3 and 2 more",
  );
  assert.equal(describeScope(emptyScope()), "Nothing");
});

test("items orders past and planned changes", () => {
  const cal: Calendar = {
    from: "",
    to: "",
    events: [
      {
        id: "1",
        at: "2026-11-11T10:00:00Z",
        kind: "compose.deploy",
        class: "deploys",
        label: "shop",
        servers: [],
        stacks: [],
        actor: "kyle",
        origin: "manual",
        decision: "blocked",
        freezeIds: [],
        state: "",
      },
    ],
    planned: [
      {
        id: "2",
        source: "Schedule",
        class: "automation",
        kind: "procedure.run",
        label: "Nightly",
        at: "2026-11-11T09:00:00Z",
        servers: [],
        stacks: [],
        automatic: true,
        link: "#Schedules",
        conflict: "wait",
      },
    ],
    freezes: [],
    bands: [],
    requests: [],
    overrides: [],
    truncated: false,
  };
  const list = items(cal);
  assert.deepEqual(
    list.map((i) => i.id),
    ["p:2", "e:1"],
  );
  assert.ok(list[0].note.includes(conflictWords("wait")));
  assert.equal(list[1].tone, "bad");
  assert.ok(list[1].note.includes("Blocked"));
});

test("feedAddress adds only the filters that narrow the feed", () => {
  const url = "https://wmi.test/api/changes/calendar.ics?token=wmical_x";
  const all = {
    kinds: feedKinds.map(([k]) => k),
    classes: classes.map(([c]) => c),
    servers: [],
    stacks: [],
  };
  assert.equal(feedAddress(url, all), url);
  assert.equal(
    feedAddress(url, {
      ...all,
      kinds: ["freezes", "planned"],
      classes: ["deploys"],
      servers: ["s1", "s2"],
    }),
    url + "&kinds=freezes%2Cplanned&classes=deploys&servers=s1%2Cs2",
  );
});

test("isChangeRefusal tells freeze refusals from other errors", () => {
  assert.equal(isChangeRefusal(423, { code: "frozen", decision: {} }), true);
  assert.equal(
    isChangeRefusal(409, { code: "approval-required", decision: {} }),
    true,
  );
  assert.equal(isChangeRefusal(409, { code: "conflict" }), false);
  assert.equal(isChangeRefusal(423, { code: "frozen" }), false);
});

test("quiet times are placed in the days shown", () => {
  const time = (starts: string, ends: string, servers = ["a"]) =>
      ({
        scope: { servers },
        schedule: { starts, ends },
      }) as unknown as import("./model").Freeze,
    from = new Date("2027-04-01T00:00:00Z"),
    bars = (...t: import("./model").Freeze[]) =>
      quietBars(t, "a", from, 10).map((b) => [b.left, b.width]);
  assert.deepEqual(bars(time("2027-04-02T00:00:00Z", "2027-04-04T00:00:00Z")), [
    [10, 20],
  ]);
  // Cut at both ends of the line.
  assert.deepEqual(bars(time("2027-03-01T00:00:00Z", "2027-05-04T00:00:00Z")), [
    [0, 100],
  ]);
  // Past, later, and of another Server.
  assert.deepEqual(
    bars(
      time("2027-03-01T00:00:00Z", "2027-03-02T00:00:00Z"),
      time("2027-05-01T00:00:00Z", "2027-05-02T00:00:00Z"),
      time("2027-04-02T00:00:00Z", "2027-04-04T00:00:00Z", ["b"]),
    ),
    [],
  );
});
