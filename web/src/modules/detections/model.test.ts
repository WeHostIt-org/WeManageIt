import { assert, test } from "../observe/lib/testing";
import {
  cleanDefinition,
  emptyDefinition,
  emptyRule,
  groupText,
  mitreURL,
  retentionProblems,
  retentionText,
  ruleProblems,
  severityLabel,
  severityTone,
  splitList,
  stateText,
  suggestSuppression,
} from "./model";

test("retention is checked with the server's bounds", () => {
  const ok = {
    detectionDays: 0,
    fileChangeDays: 7,
    secretFindingDays: 730,
    assessmentHistoryDays: 365,
    reportDays: 30,
    version: 0,
  };
  assert.deepEqual(retentionProblems(ok), []);
  assert.equal(retentionProblems({ ...ok, detectionDays: 3 }).length, 1);
  assert.equal(
    retentionProblems({ ...ok, assessmentHistoryDays: 0 }).length,
    1,
  );
  assert.equal(retentionProblems({ ...ok, reportDays: 1096 }).length, 1);
  assert.equal(retentionProblems({ ...ok, fileChangeDays: 7.5 }).length, 1);
  assert.equal(
    retentionText(0, true, 90),
    "As long as security events (90 days)",
  );
  assert.equal(retentionText(1095, false, 90), "1,095 days");
});

test("severities have a label and a tone, never a colour alone", () => {
  assert.equal(severityLabel("critical"), "Critical");
  assert.equal(severityLabel("informational"), "Informational");
  assert.equal(severityTone("high"), "bad");
  assert.equal(severityTone("medium"), "warn");
  assert.equal(severityTone("low"), "neutral");
});

test("a rule's state says when it fails or waits for its source", () => {
  assert.deepEqual(
    stateText({ state: "enabled", lastError: "", available: true }),
    {
      text: "Enabled",
      tone: "good",
    },
  );
  assert.equal(
    stateText({ state: "tuned", lastError: "", available: true }).text,
    "Enabled, Tuned",
  );
  assert.equal(
    stateText({ state: "enabled", lastError: "boom", available: true }).text,
    "Failing",
  );
  assert.equal(
    stateText({ state: "enabled", lastError: "", available: false }).text,
    "Waiting for Its Source",
  );
  assert.equal(
    stateText({ state: "draft", lastError: "", available: false }).text,
    "Draft",
  );
});

test("groups read as field and value, sorted", () => {
  assert.equal(
    groupText({ srcIp: "203.0.113.9", actor: "sam" }),
    "actor sam, srcIp 203.0.113.9",
  );
  assert.equal(groupText({}), "");
});

test("lists split on commas and lines without repeats", () => {
  assert.deepEqual(splitList(" a, b\nb,, c "), ["a", "b", "c"]);
});

test("a saved definition keeps only what its kind uses", () => {
  const d = {
    ...emptyDefinition(),
    where: "  action = block ",
    newFields: ["geo"],
  };
  const m = cleanDefinition(d);
  assert.equal(m.where, "action = block");
  assert.deepEqual(m.thresholds, []);
  assert.deepEqual(m.newFields, []);
  const t = cleanDefinition({
    ...d,
    kind: "threshold",
    thresholds: [{ where: " x ", min: 3, distinct: "" }],
  });
  assert.deepEqual(t.thresholds, [{ where: "x", min: 3 }]);
});

test("rule problems name what to fix", () => {
  const r = emptyRule();
  assert.deepEqual(ruleProblems(r), ["Give the rule a name."]);
  r.name = "x";
  r.definition = {
    ...r.definition,
    kind: "new_value",
    newFields: [],
    baselineDays: 120,
  };
  assert.deepEqual(ruleProblems(r), [
    "Choose 1 to 3 fields whose new values count.",
    "The baseline is 1 to 90 days.",
  ]);
  r.definition = {
    ...r.definition,
    kind: "threshold",
    thresholds: [{ where: "", min: 0 }],
  };
  assert.deepEqual(ruleProblems(r), [
    "Each count is at least 1 and at most 1,000,000.",
  ]);
});

test("ATT&CK techniques link to their page", () => {
  assert.equal(mitreURL("T1110"), "https://attack.mitre.org/techniques/T1110/");
  assert.equal(
    mitreURL("t1548.003"),
    "https://attack.mitre.org/techniques/T1548/003/",
  );
});

test("suppressions are suggested from a hit's group, quoted", () => {
  assert.equal(
    suggestSuppression({ srcIp: "203.0.113.9", host: 'shop "x"', port: "22" }),
    'host = "shop \\"x\\"" and port = 22 and srcIp = 203.0.113.9',
  );
  assert.equal(
    suggestSuppression({ net: "203.0.113.0/24" }),
    "net = 203.0.113.0/24",
  );
});

test("coverage says its state in words and filters the matrix", async () => {
  const { coverageText, coverageFilter, coveragePercent } =
    await import("./model");
  const tech = (
    id: string,
    status: "covered" | "drafted" | "gap",
    hits = 0,
  ) => ({
    id,
    name: id,
    status,
    enabled: status === "covered" ? 2 : 0,
    rules: [],
    hits30d: hits,
  });
  const c = {
    tactics: [
      {
        id: "TA1",
        name: "One",
        covered: 1,
        techniques: [tech("T1", "covered", 3), tech("T2", "gap")],
      },
      {
        id: "TA2",
        name: "Two",
        covered: 0,
        techniques: [tech("T3", "drafted")],
      },
    ],
    other: [],
    totals: { techniques: 3, covered: 1, drafted: 1, gaps: 1, withHits: 1 },
  };
  assert.equal(coverageText(tech("T1", "covered")).text, "Covered by 2 rules");
  assert.equal(coverageText(tech("T2", "gap")).text, "Gap");
  assert.equal(coverageText(tech("T3", "drafted")).tone, "warn");
  assert.deepEqual(
    coverageFilter(c, "gaps").map((t) => t.techniques.map((x) => x.id)),
    [["T2"], ["T3"]],
  );
  assert.deepEqual(
    coverageFilter(c, "hits").map((t) => t.id),
    ["TA1"],
  );
  assert.equal(coveragePercent(c), 33);
});
