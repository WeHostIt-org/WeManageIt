import { assert, test } from "../observe/lib/testing";
import {
  addresses,
  caseHash,
  caseMetrics,
  hoursText,
  incidentSeverity,
  itemFacts,
  linkOK,
  parseHash,
  targetText,
  type Case,
} from "./model";

const base = {
  status: "new",
  overdue: "",
  assigneeId: "",
} as unknown as Case;

test("parseHash reads Cases, settings and the links from hits and alerts", () => {
  assert.deepEqual(parseHash("#Cases"), { tab: "cases" });
  assert.deepEqual(parseHash("#Cases?tab=settings"), { tab: "settings" });
  assert.deepEqual(parseHash("#Cases?case=12"), { tab: "cases", number: 12 });
  assert.deepEqual(parseHash("#Cases?from=detection&id=5&add=1"), {
    tab: "cases",
    from: "detection",
    id: 5,
    add: true,
  });
  assert.deepEqual(parseHash("#Cases?from=alert&id=7"), {
    tab: "cases",
    from: "alert",
    id: 7,
    add: false,
  });
  assert.deepEqual(parseHash("#Cases?from=evil&id=7&case=-1"), {
    tab: "cases",
  });
  assert.equal(caseHash(3), "#Cases?case=3");
  assert.equal(caseHash(), "#Cases");
});

test("targetText names the missed target of open Cases only", () => {
  assert.equal(targetText({ ...base, overdue: "respond" }), "Response Overdue");
  assert.equal(
    targetText({ ...base, overdue: "resolve" }),
    "Resolution Overdue",
  );
  assert.equal(
    targetText({ ...base, status: "closed", overdue: "resolve" }),
    "",
  );
  assert.equal(targetText(base), "");
});

test("caseMetrics counts open, overdue, unassigned and mine", () => {
  const list = [
    { ...base, assigneeId: "me", overdue: "respond" },
    { ...base },
    { ...base, status: "closed", assigneeId: "me" },
  ] as Case[];
  assert.deepEqual(caseMetrics(list, "me"), {
    open: 2,
    overdue: 1,
    unassigned: 1,
    mine: 1,
  });
});

test("linkOK accepts https and in-app pages only", () => {
  assert.ok(linkOK("https://docs.example.com/postmortem"));
  assert.ok(linkOK("#incident/4"));
  assert.ok(!linkOK("http://example.com"));
  assert.ok(!linkOK("javascript:alert(1)"));
  assert.ok(!linkOK("#"));
});

test("itemFacts orders fields and leaves out the indicator's own", () => {
  assert.deepEqual(
    itemFacts({
      srcIp: "203.0.113.0/24",
      action: "block",
      type: "ip",
      path: "",
    }),
    [
      ["action", "block"],
      ["srcIp", "203.0.113.0/24"],
    ],
  );
});

test("addresses lists full address indicators once", () => {
  const items = [
    { kind: "indicator", data: { type: "ip", value: "203.0.113.5" } },
    { kind: "indicator", data: { type: "ip", value: "203.0.113.5" } },
    {
      kind: "indicator",
      data: { type: "ip", value: "198.51.100.0/24" },
      truncated: true,
    },
    { kind: "indicator", data: { type: "host", value: "evil.example" } },
  ] as unknown as Case["items"];
  assert.deepEqual(addresses({ items }), ["203.0.113.5"]);
});

test("incidentSeverity and hoursText", () => {
  assert.equal(incidentSeverity("critical"), 1);
  assert.equal(incidentSeverity("informational"), 4);
  assert.equal(hoursText(0), "None");
  assert.equal(hoursText(1), "1 hour");
  assert.equal(hoursText(24), "1 day");
  assert.equal(hoursText(168), "7 days");
  assert.equal(hoursText(36), "36 hours");
});
