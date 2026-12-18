import { assert, test } from "../observe/lib/testing";
import {
  broadRange,
  eventText,
  filterDecisions,
  isTarget,
  opText,
  originText,
  requestText,
  type CrowdSecRequest,
  type Decision,
} from "./model";

test("isTarget accepts an address or a range no wider than /8 or /16", () => {
  for (const t of [
    "203.0.113.5",
    "203.0.113.0/24",
    "10.0.0.0/8",
    "2001:db8::1",
    "2001:db8::/32",
  ])
    assert.ok(isTarget(t), t);
  for (const t of [
    "10.0.0.0/4",
    "2001:db8::/8",
    "203.0.113.0/33",
    "example.com",
    "203.0.113.5/x",
    "",
  ])
    assert.ok(!isTarget(t), t);
});

test("broadRange flags ranges of /16 (IPv4) or /32 (IPv6) and wider", () => {
  assert.ok(broadRange("10.0.0.0/8"));
  assert.ok(broadRange("2001:db8::/32"));
  assert.ok(!broadRange("192.0.2.0/24"));
  assert.ok(!broadRange("192.0.2.5"));
  assert.ok(!broadRange("2001:db8::/48"));
  // IPv4 ranges written in IPv6 form are judged as IPv4.
  assert.ok(broadRange("::ffff:10.0.0.0/104"));
  assert.ok(!broadRange("::ffff:192.0.2.0/120"));
});

test("originText names origins in words", () => {
  assert.equal(originText("CAPI"), "Community blocklist");
  assert.equal(originText("cscli"), "Manual");
  assert.equal(originText("crowdsec"), "Detected here");
  assert.equal(originText("custom"), "custom");
});

test("requestText and opText describe requests", () => {
  const r: CrowdSecRequest = {
    id: "1",
    op: "allowlist-add",
    scope: "",
    value: "203.0.113.5",
    params: {},
    steps: [
      { kind: "server", id: "a", name: "web-1", state: "done" },
      {
        kind: "connection",
        id: "b",
        name: "edge",
        state: "failed",
        message: "refused",
      },
    ],
    state: "partial",
    requestedBy: "kim",
    createdAt: "2026-12-01T00:00:00Z",
  };
  assert.equal(requestText(r), "1 of 2 failed");
  assert.equal(requestText({ ...r, state: "failed" }), "refused");
  assert.equal(opText(r.op), "Allow");
  assert.equal(
    eventText({
      id: 1,
      kind: "ended",
      value: "",
      scope: "",
      type: "",
      origin: "",
      scenario: "",
      actor: "",
      at: "",
      truncated: false,
    }),
    "Decision ended",
  );
});

test("filterDecisions matches value, scenario, place and type", () => {
  const d = (value: string, scenario: string, type = "ban"): Decision => ({
    source: "env:1",
    place: "web-1",
    id: 1,
    origin: "crowdsec",
    type,
    scope: "Ip",
    value,
    scenario,
    until: null,
    simulated: false,
    country: "NL",
    asName: "Example",
    firstSeen: "",
  });
  const list = [
    d("203.0.113.5", "crowdsecurity/ssh-bf"),
    d("198.51.100.1", "crowdsecurity/http-probing", "captcha"),
  ];
  assert.equal(filterDecisions(list, "ssh", "").length, 1);
  assert.equal(filterDecisions(list, "", "captcha").length, 1);
  assert.equal(filterDecisions(list, "web-1", "").length, 2);
});
