import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../lib/testing";
import { SLOChoices } from "../../status/PageSLOs";
import { BreachTable, Budget, BudgetChart, ExclusionTable } from "./SLODetail";
import { SLOFilters, SLOTable } from "./SLOs";
import {
  budgetHint,
  BurnAlert,
  burnWords,
  Indicator,
  inputOf,
} from "./SLOWizard";
import {
  blankSLO,
  defaultBurn,
  duration,
  leftWords,
  matching,
  noFilters,
  reportPath,
  services,
  share,
  sloFrom,
  sloHref,
  sourceWords,
  withSource,
  type SLO,
  type Standing,
} from "./slo";

const standing = (over: Partial<Standing> = {}): Standing => ({
  at: "2026-11-11T00:00:00Z",
  from: "2026-10-14T00:00:00Z",
  end: null,
  state: "healthy",
  good: 9975,
  total: 10000,
  unit: "events",
  achieved: 0.9975,
  budgetRemaining: 0.75,
  budgetMinutes: 403.2,
  remainingMinutes: 302.4,
  remainingEvents: 75,
  burnRates: { "1h": 2, "6h": null },
  exhaustsAt: null,
  excluded: 0,
  history: [
    { at: "2026-10-14T00:00:00Z", remaining: 1 },
    { at: "2026-11-11T00:00:00Z", remaining: 0.75 },
  ],
  ...over,
});
const slo = (over: Partial<SLO> = {}): SLO => ({
  ...blankSLO(),
  id: "s1",
  name: "Shop is up",
  sli: { type: "uptime", ref: "m1", name: "Shop" },
  target: 0.99,
  createdBy: "ada",
  updatedAt: "2026-11-11T00:00:00Z",
  rules: [],
  standing: standing(),
  ...over,
});
const html = renderToStaticMarkup;

test("a share is never rounded up to 100%", () => {
  assert.equal(share(0.99999), "99.999%");
  assert.equal(share(0.9999999), "99.999%");
  assert.equal(share(1), "100%");
  assert.equal(share(0.999), "99.9%");
  assert.equal(share(-0.5, 1), "-50%");
  assert.equal(share(null), "Unknown");
});

test("budgets read in time and failures", () => {
  assert.equal(duration(0.5), "30 s");
  assert.equal(duration(43.2), "43.2 min");
  assert.equal(duration(302.4), "5 h 2 min");
  assert.equal(duration(4320), "3 d");
  assert.equal(leftWords(standing()), "5 h 2 min or 75 failures left");
  assert.equal(
    leftWords(standing({ remainingMinutes: -30, remainingEvents: -8 })),
    "30 min or 8 failures over",
  );
  assert.equal(
    leftWords(standing({ remainingMinutes: null })),
    "Nothing measured yet",
  );
  assert.equal(
    budgetHint({ target: 0.999, windowDays: 30 }),
    "Allows 43.2 min of failure.",
  );
  assert.ok(budgetHint({ target: 1, windowDays: 30 }).startsWith("Between"));
  assert.ok(
    burnWords(defaultBurn.fast, 30).includes("2% of it is spent in 1h"),
  );
});

test("changing the source drops what only the old one used", () => {
  const uptime = { type: "uptime" as const, ref: "m1", name: "Shop" };
  assert.deepEqual(withSource(uptime, "latency"), {
    type: "latency",
    ref: "m1",
    threshold: 500,
  });
  assert.deepEqual(withSource(uptime, "flow"), { type: "flow", ref: "" });
  assert.deepEqual(withSource(uptime, "ratio"), {
    type: "ratio",
    good: "",
    total: "",
  });
  assert.equal(
    sourceWords({
      sli: { type: "latency", ref: "m1", name: "Shop", threshold: 500 },
    }),
    "Shop within 500 ms",
  );
});

test("what needs attention comes first, and services group it", () => {
  const list = [
    slo({ id: "a", name: "Fine", serviceId: "x", serviceName: "Checkout" }),
    slo({ id: "b", name: "Unmeasured", standing: null }),
    slo({
      id: "c",
      name: "Spent",
      serviceId: "y",
      serviceName: "Search",
      standing: standing({ state: "exhausted", budgetRemaining: -1 }),
    }),
  ];
  assert.deepEqual(
    matching(list, noFilters).map((s) => s.id),
    ["c", "a", "b"],
  );
  assert.deepEqual(
    matching(list, { ...noFilters, state: "unknown" }).map((s) => s.id),
    ["b"],
  );
  assert.deepEqual(
    matching(list, { ...noFilters, q: "checkout" }).map((s) => s.id),
    ["a"],
  );
  assert.deepEqual(
    services(list).map((g) => g.name),
    ["Search", "Checkout", "No service"],
  );
  const out = html(<SLOTable slos={list} grouped />);
  assert.ok(out.includes('scope="rowgroup"'));
  assert.ok(!out.includes("Actions"));
  assert.ok(
    html(
      <SLOFilters
        list={list}
        filters={noFilters}
        grouped={false}
        onChange={() => {}}
        onGrouped={() => {}}
      />,
    ).includes("Group by Service"),
  );
});

test("a row says its state in words and hides what may not be read", () => {
  const out = html(<SLOTable slos={[slo()]} />);
  assert.ok(out.includes("75% · Healthy"));
  assert.ok(out.includes('href="#observe/slos?slo=s1"'));
  const hidden = html(
    <SLOTable slos={[slo({ hidden: true, standing: null })]} />,
  );
  assert.ok(hidden.includes("Not Visible to You"));
  assert.ok(!hidden.includes("Healthy"));
  assert.ok(
    html(
      <SLOTable slos={[slo({ collectError: "Save this SLO again" })]} />,
    ).includes("Save this SLO again"),
  );
});

test("the budget view names the state, the projection and the numbers", () => {
  const st = standing({
    state: "low",
    budgetRemaining: 0.2,
    exhaustsAt: "2026-11-12T00:00:00Z",
    excluded: 12,
  });
  const out = html(<Budget slo={slo()} st={st} />);
  for (const want of [
    "Running Low",
    "Budget Spent By",
    "9,975",
    "12 left out",
    "Burn Rate, 3d",
  ])
    assert.ok(out.includes(want), want);
  const chart = html(<BudgetChart st={st} />);
  assert.ok(chart.includes('role="img"') && chart.includes("from 100%"));
  assert.ok(
    html(<BudgetChart st={standing({ history: [] })} />).includes("Too little"),
  );
});

test("breaches and exclusions say whether they are still going on", () => {
  const breach = {
    sloId: "s1",
    slo: "Shop is up",
    startedAt: "2026-11-01T00:00:00Z",
    endedAt: null,
    worst: -0.5,
  };
  assert.ok(
    html(<BreachTable breaches={[breach]} named />).includes("Still Going On"),
  );
  const x = {
    id: "x",
    title: "INC-7: Provider outage",
    reason: "Not our fault",
    startsAt: "2026-11-01T00:00:00Z",
    endsAt: null,
    createdBy: "ada",
    createdAt: "2026-11-01T00:00:00Z",
  };
  const readOnly = html(<ExclusionTable list={[x]} />);
  assert.ok(readOnly.includes("Until Resolved"));
  assert.ok(!readOnly.includes("<button"));
  assert.ok(
    html(<ExclusionTable list={[x]} onRemove={() => {}} />).includes(
      'aria-label="Count INC-7: Provider outage again"',
    ),
  );
});

test("the form keeps Core's fields out of what it saves", () => {
  const input = inputOf(slo({ window: "calendar-month", timeZone: "UTC" }));
  assert.ok(!("standing" in input) && !("id" in input) && !("rules" in input));
  assert.equal(input.timeZone, "UTC");
  const latency = html(
    <Indicator
      s={{ ...input, sli: { type: "latency", ref: "m1", threshold: 500 } }}
      set={() => {}}
    />,
  );
  assert.ok(latency.includes("Answers Within (Milliseconds)"));
  const burn = html(
    <BurnAlert
      label="Alert on a Fast Burn"
      on
      initial={defaultBurn.fast}
      windowDays={28}
      onToggle={() => {}}
      onChange={() => {}}
    />,
  );
  assert.ok(burn.includes("Tune This Alert") && !burn.includes("Use the"));
});

test("links and report addresses", () => {
  assert.equal(sloFrom(sloHref("a b")), "a b");
  assert.equal(sloFrom("#observe/slos"), "");
  assert.equal(
    reportPath({ month: "2026-11", service: "x", format: "csv" }),
    "/api/observe/slo-reports?month=2026-11&serviceId=x&format=csv",
  );
  assert.equal(
    reportPath({ month: "", service: "", format: "pdf" }),
    "/api/observe/slo-reports?format=pdf",
  );
});

test("a status page offers public SLOs only, and lets others be taken off", () => {
  const out = html(
    <SLOChoices
      list={[
        slo({ id: "a", name: "Public one", public: true }),
        slo({ id: "b", name: "Private one" }),
        slo({ id: "c", name: "Was public" }),
      ]}
      value={["a", "c"]}
      onChange={() => {}}
    />,
  );
  assert.ok(out.includes("Public one") && !out.includes("Private one"));
  assert.ok(/Was public.*no longer public/.test(out));
});
