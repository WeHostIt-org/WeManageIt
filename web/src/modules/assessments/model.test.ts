import { assert, test } from "../observe/lib/testing";
import {
  canExcept,
  checkState,
  configChanges,
  configProblems,
  exceptionProblems,
  needsApproval,
  scoreText,
  serverState,
  sortChecks,
  trendSummary,
  type AssessConfig,
  type AssessServer,
  type PackCheck,
  type PackInfo,
} from "./model";

const packs: PackInfo[] = [
  { id: "sca-ssh", name: "SSH server", checks: 17 },
  { id: "sca-audit", name: "system auditing", checks: 9 },
];

const server: AssessServer = {
  environmentId: "e1",
  name: "web-1",
  eligible: true,
  enabled: true,
  packs: [],
  everyHours: 24,
  state: "ok",
  message: "",
  checkedAt: "2026-12-10T10:00:00Z",
  tookMs: 900,
  running: false,
  score: 80,
  passed: 8,
  failed: 2,
  waived: 0,
  errors: 0,
  notApplicable: 1,
  failedCritical: 0,
  failedHigh: 1,
};

test("serverState names every state in words", () => {
  assert.equal(
    serverState({ ...server, eligible: false }).text,
    "Needs host management",
  );
  assert.equal(serverState({ ...server, enabled: false }).text, "Off");
  assert.equal(serverState({ ...server, running: true }).text, "Assessing");
  assert.equal(
    serverState({ ...server, state: "" }).text,
    "Waiting for the first run",
  );
  assert.equal(serverState(server).text, "2 checks failing");
  assert.equal(serverState({ ...server, failed: 0 }).tone, "good");
  assert.equal(
    serverState({ ...server, state: "partial", errors: 3 }).text,
    "2 checks failing, 3 not checked",
  );
  assert.equal(serverState({ ...server, state: "failed" }).tone, "bad");
});

test("scoreText rounds and shows a dash for no score", () => {
  assert.equal(scoreText(null), "-");
  assert.equal(scoreText(83.333), "83.3");
  assert.equal(scoreText(100), "100");
});

const check = (over: Partial<PackCheck>): PackCheck => ({
  checkId: "c",
  title: "T",
  severity: "medium",
  status: "pass",
  ...over,
});

test("checks that need someone sort first, excepted ones last", () => {
  const sorted = sortChecks([
    check({ checkId: "pass", status: "pass" }),
    check({ checkId: "low", status: "fail", severity: "low" }),
    check({
      checkId: "waived",
      status: "fail",
      severity: "critical",
      findingState: "waived",
    }),
    check({ checkId: "crit", status: "fail", severity: "critical" }),
    check({ checkId: "err", status: "error" }),
  ]).map((c) => c.checkId);
  assert.equal(sorted.join(","), "crit,low,err,pass,waived");
  assert.equal(
    checkState(check({ status: "fail", findingState: "waived" })).text,
    "Excepted",
  );
  assert.equal(checkState(check({ status: "error" })).text, "Not checked");
  assert.ok(canExcept(check({ status: "fail" })));
  assert.ok(!canExcept(check({ status: "fail", waiverStatus: "pending" })));
  assert.ok(!canExcept(check({ status: "pass" })));
});

const config: AssessConfig = {
  environmentId: "e1",
  enabled: false,
  packs: [],
  everyHours: 24,
  version: 0,
};

test("configChanges and configProblems describe a save", () => {
  assert.deepEqual(configChanges(config, config, packs), []);
  assert.deepEqual(
    configChanges(
      config,
      { ...config, enabled: true, packs: ["sca-ssh"], everyHours: 12 },
      packs,
    ),
    ["Turns assessment on", "Runs SSH server", "Runs every 12 hours"],
  );
  assert.deepEqual(configProblems({ ...config, everyHours: 0 }, packs), [
    "Assess every 1 to 168 hours.",
  ]);
  assert.deepEqual(configProblems({ ...config, packs: ["sca-nope"] }, packs), [
    "Unknown pack sca-nope.",
  ]);
});

test("trendSummary says the trend in words", () => {
  assert.equal(trendSummary([]), "No scores yet.");
  assert.equal(
    trendSummary([
      { day: "2026-12-01", score: 60, passed: 6, failed: 4, waived: 0 },
      { day: "2026-12-02", score: null, passed: 0, failed: 0, waived: 0 },
      { day: "2026-12-10", score: 72.5, passed: 7, failed: 3, waived: 0 },
    ]),
    "Score 72.5 on 2026-12-10, up 12.5 since 2026-12-01.",
  );
});

test("exceptions need a reason, checks and an end within the limit", () => {
  const now = new Date("2026-12-10T00:00:00Z");
  const base = {
    environmentId: "e1",
    checks: ["c"],
    reason: "Old clients",
    kind: "accept" as const,
    expiresAt: "2027-01-09T23:59:59Z",
  };
  assert.deepEqual(exceptionProblems(base, ["medium"], now), []);
  assert.deepEqual(
    exceptionProblems({ ...base, reason: " " }, ["medium"], now),
    ["Give a reason."],
  );
  assert.deepEqual(
    exceptionProblems(
      { ...base, expiresAt: "2026-12-01T00:00:00Z" },
      ["medium"],
      now,
    ),
    ["Choose an end date in the future."],
  );
  assert.deepEqual(
    exceptionProblems(
      { ...base, expiresAt: "2027-06-01T00:00:00Z" },
      ["critical"],
      now,
    ),
    ["End it within 90 days for critical checks."],
  );
  assert.ok(needsApproval(["low", "high"]));
  assert.ok(!needsApproval(["low", "medium"]));
});
