import { assert, test } from "../observe/lib/testing";
import {
  andWhere,
  columns,
  comparison,
  emptyHunt,
  huntProblems,
  pivotsOf,
  queryInput,
  queryToRule,
  quote,
  type HuntResult,
} from "./model";

test("quote escapes quotes and backslashes for the condition language", () => {
  assert.equal(quote("plain"), '"plain"');
  assert.equal(quote('a"b\\c'), '"a\\"b\\\\c"');
});

test("andWhere narrows a condition, keeping or-groups together", () => {
  assert.equal(andWhere("", 'x = "1"'), 'x = "1"');
  assert.equal(andWhere('a = "1"', 'b = "2"'), 'a = "1" and b = "2"');
  assert.equal(
    andWhere('a = "1" or a = "2"', 'b = "3"'),
    '(a = "1" or a = "2") and b = "3"',
  );
});

test("pivotsOf follows addresses into other sources, the audit trail only for administrators", () => {
  const p = pivotsOf(
    "events",
    { srcIp: "203.0.113.9", action: "block" },
    false,
  );
  assert.equal(p.length, 1);
  assert.equal(p[0].field, "srcIp");
  const where = p[0].elsewhere.map((o) => `${o.source}:${o.where}`);
  assert.deepEqual(where, [
    'flows:remote = "203.0.113.9"',
    'logs:bodyIp = "203.0.113.9"',
  ]);
  const admin = pivotsOf("events", { srcIp: "203.0.113.9" }, true);
  assert.ok(
    admin[0].elsewhere.some((o) => o.where === 'address = "203.0.113.9"'),
  );
  const flows = pivotsOf("flows", { process: "nginx", server: "web-1" }, true);
  assert.deepEqual(
    flows.map((x) => x.kind),
    ["server", "process"],
  );
});

test("huntProblems checks the period, fields and source", () => {
  assert.deepEqual(huntProblems(emptyHunt(), []), []);
  const bad = {
    ...emptyHunt("logs"),
    hours: 500,
    facets: ["a", "b", "c", "d"],
  };
  const p = huntProblems(bad, [
    { source: "logs", available: false, fields: [] },
  ]);
  assert.equal(p.length, 3);
});

test("comparison says how the period moved", () => {
  const r = {
    compared: true,
    matched: 30,
    previousMatched: 10,
    more: false,
    previousMore: false,
  } as HuntResult;
  assert.equal(
    comparison(r),
    "30 matches against 10 the period before, up 200%.",
  );
  assert.equal(
    comparison({ ...r, previousMatched: 0 }),
    "30 matches; none the period before.",
  );
  assert.equal(
    comparison({ ...r, previousMatched: 30, more: true }),
    "The same as the period before: 30 (counts are of the records read).",
  );
  assert.equal(comparison({ ...r, compared: false }), "");
});

test("queryToRule makes a draft match rule from a hunt", () => {
  const r = queryToRule(
    {
      ...emptyHunt("flows"),
      where: " port = 4444 ",
      facets: ["server", "remote"],
    },
    "",
  );
  assert.equal(r.status, "draft");
  assert.equal(r.definition.source, "flows");
  assert.equal(r.definition.kind, "match");
  assert.equal(r.definition.where, "port = 4444");
  assert.deepEqual(r.definition.groupBy, ["remote"]);
  assert.equal(r.name, "Hunt: port = 4444");
  assert.equal(queryToRule(emptyHunt(), "Mine").name, "Mine");
});

test("columns picks the commonest fields after time and Server", () => {
  const recs: {
    key: string;
    at: string;
    title: string;
    fields: Record<string, string>;
  }[] = [
    {
      key: "1",
      at: "",
      title: "",
      fields: { at: "x", server: "s", a: "1", b: "2" },
    },
    { key: "2", at: "", title: "", fields: { a: "1", c: "3" } },
  ];
  assert.deepEqual(columns(recs, 2), ["a", "b"]);
});

test("queryInput trims and keeps the version only when editing", () => {
  const q = queryInput(emptyHunt(), " Name ", " d ", true);
  assert.equal(q.name, "Name");
  assert.equal("version" in q, false);
  assert.equal(queryInput(emptyHunt(), "n", "", false, 3).version, 3);
});
