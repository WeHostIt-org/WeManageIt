import { assert, test } from "../observe/lib/testing";
import {
  joinMinutes,
  lossesTotal,
  matches,
  minutesText,
  objectivesLink,
  protectionTone,
  protectorText,
  scoreText,
  scoreTone,
  settingsProblems,
  splitMinutes,
  type Service,
  type Settings,
} from "./model";

const base: Service = {
  key: "stack:1",
  kind: "stack",
  name: "Shop",
  objective: null,
  protection: "protected",
  lastCopy: null,
  dataAgeMinutes: null,
  rpoStatus: "not-set",
  rtoStatus: "not-set",
  lastTested: null,
  testStatus: "tested",
  copies: 2,
  sites: [],
  siteStatus: "offsite",
  site: "",
  protectors: [],
  findings: [],
  score: 100,
};

test("durations round-trip through the largest exact unit", () => {
  assert.deepEqual(splitMinutes(0), { value: "", unit: "hours" });
  assert.deepEqual(splitMinutes(90), { value: "90", unit: "minutes" });
  assert.deepEqual(splitMinutes(240), { value: "4", unit: "hours" });
  assert.deepEqual(splitMinutes(2880), { value: "2", unit: "days" });
  assert.equal(joinMinutes("", "hours"), 0);
  assert.equal(joinMinutes("4", "hours"), 240);
  assert.equal(joinMinutes("1.5", "hours"), 90);
  assert.equal(joinMinutes("-1", "hours"), null);
  assert.equal(joinMinutes("abc", "days"), null);
  assert.equal(joinMinutes("400", "days"), null);
});

test("minutes read in words", () => {
  assert.equal(minutesText(45), "45 min");
  assert.equal(minutesText(240), "4 h");
  assert.equal(minutesText(4320), "3 days");
});

test("unknown and partial never look fine", () => {
  assert.equal(protectionTone("unknown"), "unknown");
  assert.equal(protectionTone("partial"), "warn");
  assert.equal(protectionTone("none"), "bad");
  assert.equal(scoreTone(null), "unknown");
  assert.equal(scoreTone(95), "good");
  assert.equal(scoreTone(10), "bad");
});

test("filters pick services by state, kind and name", () => {
  const unknown = {
    ...base,
    key: "server:1",
    kind: "server",
    name: "Alpha",
    protection: "unknown" as const,
    score: 0,
  };
  const breached = {
    ...base,
    key: "stack:2",
    name: "Billing",
    rpoStatus: "breached" as const,
    score: 60,
    findings: [
      {
        code: "rpo_breach",
        severity: "warning" as const,
        message: "",
        points: 40,
      },
    ],
  };
  const list = [base, unknown, breached];
  assert.deepEqual(
    list.filter((s) => matches(s, "attention", "", "")).map((s) => s.key),
    ["server:1", "stack:2"],
  );
  assert.deepEqual(
    list.filter((s) => matches(s, "unknown", "", "")).map((s) => s.key),
    ["server:1"],
  );
  assert.deepEqual(
    list.filter((s) => matches(s, "rpo", "", "")).map((s) => s.key),
    ["stack:2"],
  );
  assert.deepEqual(
    list.filter((s) => matches(s, "all", "stack", "bill")).map((s) => s.key),
    ["stack:2"],
  );
});

test("the score and its losses read consistently", () => {
  const r = {
    score: 61.7,
    services: 3,
    losses: [
      {
        code: "unknown",
        label: "Protection unknown",
        points: 33.3,
        services: 1,
      },
      { code: "no_objective", label: "No RPO set", points: 5, services: 1 },
    ],
  };
  assert.equal(scoreText(r), "61.7");
  assert.equal(lossesTotal(r), 38.3);
  assert.equal(scoreText({ score: null, services: 0, losses: [] }), "No score");
});

test("protectors the person may not open are counted, not named", () => {
  assert.equal(protectorText([]), "None");
  assert.equal(
    protectorText([
      { source: "policy", id: "1", name: "Nightly" },
      { source: "policy", hidden: true },
    ]),
    "Nightly, 1 you cannot open",
  );
});

test("settings problems", () => {
  const s: Settings = {
    kinds: [],
    intervalMinutes: 2,
    testDays: 0,
    alertRpo: true,
    alertUntested: true,
    locationSites: {},
    publishApproval: false,
    approvalGroups: [],
    selfApproval: false,
    maxPlans: 0,
    runApproval: false,
    maxActiveRuns: 0,
    notifyRuns: true,
    drillTag: "recovery-drill",
    maxDrillMinutes: 240,
    notifyDrills: true,
    cutoverResolvers: ["1.1.1.1"],
    version: 0,
    updatedBy: "",
    updatedAt: "",
  };
  assert.equal(settingsProblems(s).length, 5);
  assert.equal(
    settingsProblems({
      ...s,
      kinds: ["server"],
      intervalMinutes: 30,
      testDays: 90,
      maxPlans: 500,
      maxActiveRuns: 20,
    }).length,
    0,
  );
  assert.equal(
    settingsProblems({
      ...s,
      kinds: ["server"],
      intervalMinutes: 30,
      testDays: 90,
      maxPlans: 500,
      maxActiveRuns: 20,
      drillTag: "not a tag",
      maxDrillMinutes: 5,
    }).length,
    2,
  );
});

test("links to Recovery objectives carry their filter", () => {
  assert.equal(objectivesLink(), "#Recovery%20objectives");
  assert.equal(
    objectivesLink({ service: "server:a" }),
    "#Recovery%20objectives?service=server%3Aa",
  );
});
