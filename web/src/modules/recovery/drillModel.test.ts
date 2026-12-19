import { assert, test } from "../observe/lib/testing";
import {
  cleanupStatus,
  measuredText,
  resultTone,
  scheduleProblems,
  positiveAmount,
  scheduleStatus,
  endpointLines,
  endpointProblem,
  portList,
  targetProblems,
  targetWhere,
  type DrillResult,
  type DrillTarget,
  type DrillSchedule,
} from "./drillModel";

const result = (over: Partial<DrillResult>): DrillResult => ({
  runId: "r",
  planId: "p",
  planName: "Shop",
  target: "Scratch",
  service: "server:a",
  name: "alpha",
  counted: true,
  why: "",
  rtoMinutes: 30,
  rtoSeconds: 600,
  rtoWithin: true,
  rpoMinutes: 240,
  rpoSeconds: 3600,
  rpoWithin: true,
  method: "Measured in a drill",
  at: "2026-12-16T12:00:00Z",
  ...over,
});

test("measured times say how they compare with the objective", () => {
  assert.equal(
    measuredText("RTO", 600, 30, true),
    "RTO 10 min 0 s, within 30 min",
  );
  assert.equal(
    measuredText("RPO", 7200, 60, false),
    "RPO 2 h 0 min, over 60 min",
  );
  assert.equal(
    measuredText("RPO", 60, 0, null),
    "RPO 1 min 0 s; no objective set",
  );
  assert.equal(measuredText("RTO", null, 30, null), "RTO not measured");
});

test("a result over an objective is bad and one not counted is neutral", () => {
  assert.equal(resultTone(result({})), "good");
  assert.equal(resultTone(result({ rpoWithin: false })), "bad");
  assert.equal(
    resultTone(result({ counted: false, rtoSeconds: null, rtoWithin: null })),
    "neutral",
  );
  assert.equal(
    resultTone(result({ rtoWithin: null, rpoWithin: null })),
    "neutral",
  );
});

test("cleanup and schedule states read as words", () => {
  assert.equal(cleanupStatus(""), null);
  assert.deepEqual(cleanupStatus("leftovers"), ["Leftovers Found", "bad"]);
  const s = { enabled: false, pausedReason: "" } as DrillSchedule;
  assert.deepEqual(scheduleStatus(s), ["Off", "neutral"]);
  assert.deepEqual(scheduleStatus({ ...s, pausedReason: "Paused: gone" }), [
    "Paused",
    "bad",
  ]);
  assert.deepEqual(scheduleStatus({ ...s, enabled: true }), [
    "Scheduled",
    "good",
  ]);
});

test("a schedule form keeps Core's limits", () => {
  assert.deepEqual(
    scheduleProblems({ planId: "p", targetId: "t", everyDays: 30 }),
    [],
  );
  assert.equal(
    scheduleProblems({ planId: "", targetId: "", everyDays: 0 }).length,
    3,
  );
  assert.equal(
    scheduleProblems({ planId: "p", targetId: "t", everyDays: 367 }).length,
    1,
  );
});

test("drill target kinds say what they run on and what they need", () => {
  const base = {
    name: "Scratch",
    kind: "server" as const,
    serverId: "",
    cloudConnection: "",
    cloudType: "",
    cloudLocation: "",
    cloudImage: "",
    sandboxImage: "",
    prepareMinutes: 30,
  };
  assert(targetProblems(base).length === 1, "a Server target needs a Server");
  assert(
    targetProblems({ ...base, kind: "cloud" }).length === 2,
    "a cloud target needs its connection, server and cost caps",
  );
  assert(
    targetProblems({
      ...base,
      kind: "cloud",
      cloudConnection: "c",
      cloudType: "cx22",
      cloudLocation: "fsn1",
      cloudImage: "debian-12",
      drillCostCap: "5",
      monthlyCostCap: "12.50",
    }).length === 0,
    "a complete cloud target",
  );
  assert(
    targetProblems({
      ...base,
      kind: "docker",
      serverId: "s",
      sandboxImage: "alpine:3.20",
      prepareMinutes: 2,
    }).length === 1,
    "too little time to prepare",
  );
  const t = {
    kind: "cloud",
    connectionName: "Example Cloud",
    cloudType: "cx22",
    cloudLocation: "fsn1",
    serverName: "",
    drillCostCap: "5.00",
    monthlyCostCap: "20.00",
    currency: "EUR",
    monthCost: "1.20",
  } as DrillTarget;
  assert(
    targetWhere(t) ===
      "New server per drill on Example Cloud (cx22, fsn1); caps 5.00 EUR per drill, 20.00 EUR per month, 1.20 EUR spent this month",
    targetWhere(t),
  );
});

test("production endpoints are IP addresses with a port", () => {
  assert(endpointProblem("10.0.0.20:5432") === "", "an IPv4 endpoint");
  assert(endpointProblem("[2001:db8::1]:443") === "", "an IPv6 endpoint");
  assert(endpointProblem("db.example.com:5432") !== "", "a name");
  assert(endpointProblem("10.0.0.20:70000") !== "", "a bad port");
  assert(
    endpointLines("10.0.0.20:5432\n\n 10.0.0.21:22 ").length === 2,
    "one per line",
  );
  assert(portList("22, 5432").join(" ") === "22 5432", "ports");
});

test("cost caps are decimals above zero", () => {
  assert(positiveAmount("5") && positiveAmount("12.50"), "amounts");
  assert(
    !positiveAmount("0") && !positiveAmount("-1") && !positiveAmount("1,5"),
    "not amounts",
  );
});
