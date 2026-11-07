import { assert, test } from "../observe/lib/testing";
import {
  filterBans,
  hourlyBars,
  isAddress,
  protectedLines,
  requestText,
  seconds,
  stateText,
  type BannedAddress,
  type Fail2banRequest,
} from "./model";

test("isAddress accepts one IPv4 or IPv6 address only", () => {
  for (const a of [
    "203.0.113.5",
    "2001:db8::1",
    "::1",
    "::ffff:192.0.2.1",
    "2001:db8:0:0:0:0:0:1",
  ])
    assert.ok(isAddress(a), a);
  for (const a of [
    "203.0.113.0/24",
    "256.1.1.1",
    "01.2.3.4",
    "1.2.3",
    "2001:db8::1::2",
    "host.example",
    "",
    "1.2.3.4; reboot",
  ])
    assert.ok(!isAddress(a), a);
});

test("seconds describes Fail2ban times", () => {
  assert.equal(seconds(600), "10 min");
  assert.equal(seconds(3600), "1 h");
  assert.equal(seconds(86400 * 7), "7 d");
  assert.equal(seconds(45), "45 s");
  assert.equal(seconds(-1), "Permanent");
  assert.equal(seconds(null), "Unknown");
});

test("filterBans narrows by jail and text", () => {
  const bans: BannedAddress[] = [
    {
      jail: "sshd",
      address: "203.0.113.5",
      bannedAt: null,
      endsAt: null,
      firstSeen: "",
    },
    {
      jail: "nginx",
      address: "198.51.100.7",
      bannedAt: null,
      endsAt: null,
      firstSeen: "",
    },
  ];
  assert.equal(filterBans(bans, "", "").length, 2);
  assert.equal(filterBans(bans, "", "sshd")[0].address, "203.0.113.5");
  assert.equal(filterBans(bans, "198.51", "").length, 1);
  assert.equal(filterBans(bans, "NGINX", "").length, 1);
  assert.equal(filterBans(bans, "198.51", "sshd").length, 0);
});

test("hourlyBars groups a week by day", () => {
  const start = Date.UTC(2026, 10, 1, 12);
  const week = Array.from({ length: 168 }, (_, i) => ({
    at: new Date(start + i * 3600_000).toISOString(),
    bans: 1,
  }));
  const bars = hourlyBars(week);
  assert.ok(bars.categories.length >= 7 && bars.categories.length <= 8);
  assert.equal(
    bars.values.reduce((a, b) => a + b, 0),
    168,
  );
  assert.equal(hourlyBars(week.slice(0, 24)).values.length, 24);
});

test("states and requests read in words", () => {
  assert.deepEqual(stateText("ok"), { tone: "good", text: "Running" });
  assert.equal(
    stateText("unavailable", "Start the agent with -host-root").text,
    "Start the agent with -host-root",
  );
  const r: Fail2banRequest = {
    id: "r",
    op: "ban",
    address: "203.0.113.5",
    jail: "sshd",
    state: "partial",
    requestedBy: "kim",
    createdAt: "",
    steps: [
      { environmentId: "a", server: "a", jail: "sshd", state: "done" },
      {
        environmentId: "b",
        server: "b",
        jail: "sshd",
        state: "failed",
        message: "x",
      },
    ],
  };
  assert.equal(requestText(r), "1 of 2 failed");
  assert.equal(
    requestText({ ...r, state: "approval" }),
    "Waiting for approval",
  );
  assert.deepEqual(
    protectedLines(" 10.0.0.0/8\n\n203.0.113.10, 2001:db8::/32 "),
    ["10.0.0.0/8", "203.0.113.10", "2001:db8::/32"],
  );
});
