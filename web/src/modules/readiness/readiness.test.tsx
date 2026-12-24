import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import {
  CustomTable,
  PreviewList,
  QueryEditor,
  RuleTable,
  SettingsForm,
} from "./Manage";
import {
  CardTable,
  Heatmap,
  OverviewPanels,
  ServiceFilters,
} from "./Readiness";
import { CheckTable, ExemptionTable, ServiceCard, Trend } from "./Scorecard";
import {
  blankCheck,
  changeWords,
  checkInput,
  isReadiness,
  missing,
  newLevel,
  nextWords,
  noFilters,
  rankAt,
  routeFrom,
  ruleWords,
  serviceHref,
  toneOf,
  viewHref,
  type Catalog,
  type Exemption,
  type Level,
  type Overview,
  type Result,
  type Rule,
  type ServiceView,
  type Settings,
} from "./model";

const html = renderToStaticMarkup;
const levels: Level[] = [
  { id: "level-1", name: "Started", score: 40, required: ["owner"] },
  { id: "level-2", name: "Ready", score: 80, required: [] },
];
const result = (over: Partial<Result>): Result => ({
  key: "owner",
  name: "Owner",
  group: "Ownership",
  state: "pass",
  detail: "",
  weight: 10,
  ...over,
});
const exemption: Exemption = {
  id: "e1",
  serviceId: "s1",
  service: "Shop",
  check: "slo",
  checkName: "Service level",
  reason: "Launches in March",
  expiresAt: "2027-03-01T00:00:00Z",
  createdBy: "ada",
  createdAt: "2026-12-01T00:00:00Z",
  endedAt: null,
  endedBy: "",
  state: "active",
};
const service = (over: Partial<ServiceView> = {}): ServiceView => ({
  id: "s1",
  name: "Shop",
  ownerId: "g1",
  ownerName: "Payments",
  tier: 1,
  stage: "",
  project: "",
  score: 55,
  level: { id: "level-1", name: "Started" },
  next: { id: "level-2", name: "Ready", score: 80, checks: ["backup"] },
  rank: 1,
  met: 1,
  missing: 2,
  exempt: 1,
  checks: [
    result({}),
    result({
      key: "runbook",
      name: "Runbook",
      group: "Response",
      state: "unknown",
      weight: 10,
      fix: "Add one",
      link: "https://docs.example.com/runbooks",
    }),
    result({
      key: "backup",
      name: "Recent backup",
      group: "Recovery",
      state: "fail",
      detail: "1 of 2 has no backup",
      weight: 15,
      fix: "Protect it",
      link: "#Recovery",
    }),
    result({ key: "slo", name: "Service level", state: "exempt", exemption }),
    result({ key: "tls", name: "Valid TLS", state: "hidden" }),
  ],
  shortfalls: [
    { ruleId: "r1", rule: "Tier 1 is Ready", level: "Ready", blocks: true },
  ],
  collectedAt: "2026-12-20T10:00:00Z",
  change: -12,
  trend: [
    { day: "2026-12-01", score: 67 },
    { day: "2026-12-20", score: 55 },
  ],
  exemptions: [exemption],
  manage: true,
  ...over,
});
const overview: Overview = {
  services: 2,
  score: 60,
  below: 1,
  levels: levels.map((l, i) => ({ ...l, services: i })),
  heatmap: [
    {
      ownerId: "g1",
      ownerName: "Payments",
      tier: 1,
      services: 1,
      score: 85,
      below: 0,
    },
    { ownerId: "", ownerName: "", tier: 0, services: 1, score: 35, below: 1 },
  ],
  teams: [
    {
      ownerId: "g1",
      ownerName: "Payments",
      tier: 0,
      services: 1,
      score: 85,
      below: 0,
    },
    { ownerId: "", ownerName: "", tier: 0, services: 1, score: 35, below: 1 },
  ],
  tiers: [
    { ownerId: "", ownerName: "", tier: 1, services: 1, score: 85, below: 0 },
    { ownerId: "", ownerName: "", tier: 0, services: 1, score: 35, below: 1 },
  ],
  gaps: [{ check: "slo", name: "Service level", services: 1, applies: 2 }],
  slipped: [
    {
      id: "s1",
      name: "Shop",
      tier: 1,
      from: 90,
      to: 55,
      fromLevel: "Ready",
      toLevel: "",
      lost: ["Runbook"],
    },
  ],
  trend: [],
  collectedAt: "2026-12-20T10:00:00Z",
  manage: true,
};

test("the address holds the service, the view and its filters", () => {
  assert.equal(routeFrom("#Readiness").view, "overview");
  assert.equal(routeFrom(serviceHref("a/b")).service, "a/b");
  assert.equal(routeFrom("#readiness/%").service, "");
  assert.equal(routeFrom("#readiness?view=constructor").view, "overview");
  const f = { ...noFilters, owner: "none", tier: "0", below: true };
  const back = routeFrom(viewHref("services", f));
  assert.equal(back.view, "services");
  assert.deepEqual(back.filters, f);
  assert.equal(viewHref("overview"), "#readiness");
  assert.ok(isReadiness("#readiness/x") && isReadiness("#Readiness"));
  assert.ok(!isReadiness("#readinessx"));
});

test("what is missing comes heaviest first, without what does not count", () => {
  assert.deepEqual(
    missing(service()).map((c) => c.key),
    ["backup", "runbook"],
  );
});

test("levels, changes and rules read in words", () => {
  assert.equal(toneOf(0, 2), "bad");
  assert.equal(toneOf(1, 2), "warn");
  assert.equal(toneOf(2, 2), "good");
  assert.equal(rankAt(79, levels), 1);
  assert.equal(changeWords(null), "No earlier score");
  assert.equal(changeWords(3), "+3 in a week");
  const name = () => "Recent backup";
  assert.equal(
    nextWords(service(), name),
    "Ready takes a score of 80 and Recent backup",
  );
  assert.equal(nextWords(service({ next: null }), name), "The highest level");
  const rule = { tiers: [1, 2], levelId: "level-2", alert: true, block: false };
  assert.equal(
    ruleWords(rule, levels),
    "Tier 1, Tier 2 must reach Ready: raises an alert.",
  );
  assert.ok(
    ruleWords({ ...rule, alert: false }, levels).endsWith("shown only."),
  );
});

test("a new level gets an ID that no level uses", () => {
  const two = [levels[0], { ...levels[1], id: "level-3", score: 98 }];
  const l = newLevel(two);
  assert.equal(l.id, "level-4");
  assert.equal(l.score, 100);
});

test("saving a check sends only what its kind uses", () => {
  const c = blankCheck();
  c.query!.conditions = [{ field: "tier", op: "set", value: "left over" }];
  c.query!.partKind = "container";
  const inventory = checkInput(c) as Record<string, unknown>;
  assert.deepEqual(inventory.query, {
    of: "service",
    partKind: "",
    need: "every",
    conditions: [{ field: "tier", op: "set", value: "" }],
  });
  assert.ok(!("flowId" in inventory));
  const flow = checkInput({ ...c, kind: "flow", flowId: "f1" });
  assert.ok(!("query" in flow) && "everyHours" in flow);
});

test("a scorecard says what is missing and how to fix it", () => {
  const card = html(
    <ServiceCard service={service()} onExempt={() => {}} onEnd={() => {}} />,
  );
  for (const words of [
    "Below Ready",
    "Its deployments are blocked.",
    "55 of 100",
    "−12 in a week",
    "1 of 3",
    "1 of 2 has no backup",
    "Protect it",
    'href="#Recovery"',
    "Not Visible to You",
    "Launches in March",
    "In Force",
  ])
    assert.ok(card.includes(words), words);
  // A link out of the app opens apart from it, without a referrer.
  assert.ok(
    /href="https:\/\/docs\.example\.com\/runbooks" target="_blank" rel="noreferrer"/.test(
      card,
    ),
  );
  assert.ok(
    html(<ServiceCard service={service({ collectedAt: null })} />).includes(
      "has not been evaluated yet",
    ),
  );
});

test("people who may not manage readiness get no actions", () => {
  const read = html(<ServiceCard service={service()} />);
  assert.ok(!read.includes("<button"));
  const table = html(<CheckTable checks={service().checks} />);
  assert.ok(!table.includes("Actions"));
  assert.ok(!html(<ExemptionTable list={[exemption]} />).includes("<button"));
});

test("only an exemption in force can be ended", () => {
  const ended = { ...exemption, id: "e2", state: "expired" as const };
  const table = html(
    <ExemptionTable list={[exemption, ended]} onEnd={() => {}} />,
  );
  assert.equal(table.split("<button").length - 1, 1);
});

test("the table of teams and tiers opens the services behind a number", () => {
  const map = html(<Heatmap o={overview} />);
  assert.ok(map.includes("Tier 1 (Critical)"));
  assert.ok(
    map.includes('href="#readiness?view=services&amp;owner=g1&amp;tier=1"'),
  );
  assert.ok(
    map.includes('href="#readiness?view=services&amp;owner=none&amp;tier=0"'),
  );
  assert.ok(map.includes("1 below a rule"));
  assert.ok(map.includes("rd-heat good") && map.includes("rd-heat bad"));
});

test("the overview shows gaps and what slipped", () => {
  const o = html(<OverviewPanels o={overview} />);
  assert.ok(o.includes("Not met by 1 of 2 services"));
  assert.ok(o.includes("Score 90 to 55, Ready to no level"));
  assert.ok(o.includes("Lost: Runbook"));
  assert.ok(o.includes("below=1"));
});

test("services list their level, rule and gaps", () => {
  const t = html(<CardTable cards={[service()]} levels={levels} />);
  assert.ok(t.includes('href="#readiness/s1"'));
  assert.ok(t.includes("deployments blocked"));
  assert.ok(t.includes("Recent backup, Runbook"));
});

const settings: Settings = {
  weights: { owner: 25 },
  levels,
  backupHours: 48,
  restoreTestDays: 90,
  tlsDays: 14,
  intervalMinutes: 60,
  historyDays: 400,
  alertSlipped: false,
  version: 3,
  updatedBy: "ada",
  updatedAt: "2026-12-20T10:00:00Z",
};
const catalog: Catalog = {
  checks: [
    {
      key: "owner",
      name: "Owner",
      group: "Ownership",
      description: "",
      weight: 25,
      defaultWeight: 10,
      custom: false,
    },
    {
      key: "slo",
      name: "Service level",
      group: "Observability",
      description: "",
      weight: 0,
      defaultWeight: 5,
      custom: false,
    },
  ],
  levels,
  manage: true,
  custom: [],
  fields: ["name", "tier"],
  comparisons: ["is", "set"],
  flows: true,
};

test("filters offer the levels as named, and only checks that count", () => {
  const f = html(
    <ServiceFilters
      filters={noFilters}
      teams={overview.teams}
      catalog={catalog}
      onChange={() => {}}
    />,
  );
  assert.ok(f.includes("Started") && f.includes("No Level"));
  assert.ok(f.includes("Payments") && f.includes("No Team"));
  assert.ok(f.includes(">Owner<") && !f.includes(">Service level<"));
});

test("settings show weights as saved and as they come", () => {
  const s = html(
    <SettingsForm
      settings={settings}
      checks={catalog.checks}
      onSaved={() => {}}
    />,
  );
  assert.ok(s.includes('value="Started"') && s.includes('value="Ready"'));
  assert.ok(s.includes('value="25"') && s.includes('value="5"'));
  assert.ok(s.includes("1 check required"));
  assert.ok(s.includes("Move Ready down a level"));
});

test("rules and custom checks tell their state", () => {
  const rule: Rule = {
    id: "r1",
    name: "Tier 1",
    tiers: [1],
    levelId: "level-2",
    alert: false,
    block: true,
    enabled: false,
    version: 1,
    updatedBy: "",
    updatedAt: "",
  };
  const rules = html(
    <RuleTable rules={[rule]} levels={levels} actions={() => []} />,
  );
  assert.ok(rules.includes("blocks deployments") && rules.includes("Off"));
  const flow = {
    ...blankCheck(),
    id: "c1",
    name: "Records",
    kind: "flow" as const,
    flowName: "Change records",
    error: "The Flow failed",
  };
  const checks = html(<CustomTable checks={[flow]} actions={() => []} />);
  assert.ok(checks.includes("The Flow Change records, every 24 h"));
  assert.ok(checks.includes("The Flow failed"));
});

test("a condition hides the value it does not use, and names its fact", () => {
  const editor = (op: string, field: string) =>
    html(
      <QueryEditor
        query={{
          of: "parts",
          partKind: "container",
          need: "none",
          conditions: [{ field, op, value: "" }],
        }}
        fields={catalog.fields}
        comparisons={catalog.comparisons}
        onChange={() => {}}
      />,
    );
  assert.ok(!editor("set", "name").includes(">Value<"));
  assert.ok(editor("is", "facts.image").includes('value="image"'));
  assert.ok(editor("is", "name").includes("No Part Matches"));
});

test("a preview counts who passes", () => {
  const list = [
    { id: "1", name: "Shop", state: "pass" as const, detail: "" },
    { id: "2", name: "Blog", state: "fail" as const, detail: "No match" },
  ];
  assert.ok(
    html(<PreviewList list={list} />).includes("1 of 2 services meet it"),
  );
  assert.ok(html(<PreviewList list={[]} />).includes("no service to ask"));
});

test("a line needs two days", () => {
  const one = [{ day: "2026-12-01", score: 10 }];
  assert.ok(html(<Trend points={one} label="It" />).includes("two days"));
  const chart = html(<Trend points={service().trend} label="Its score" />);
  assert.ok(chart.includes('role="img"') && chart.includes("went from 67"));
});
