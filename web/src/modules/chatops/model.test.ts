import { assert, test } from "../observe/lib/testing";
import { body, draftOf, requestIn, setupSteps } from "./model";

test("a connection's body keeps only its platform's fields", () => {
  const d = {
    ...draftOf(),
    name: " Ops ",
    allowPrivate: true,
    settings: { teamId: " T1 ", server: "https://chat.example.com" },
    secrets: { botToken: "", signingSecret: " s ", asToken: "x" },
    channels: [
      { channel: " C1 ", name: "Ops", commands: ["status"], runnable: ["a"] },
      { channel: "C2", name: "", commands: ["run"], runnable: ["a"] },
    ],
  };
  const out = body(d, {
    name: "slack",
    label: "Slack",
    settings: ["teamId"],
    secrets: ["botToken", "signingSecret"],
    appOnly: false,
  });
  assert.equal(out.name, "Ops");
  assert.deepEqual(out.settings, { teamId: "T1" });
  // An empty secret is left out, so the stored one stays.
  assert.deepEqual(out.secrets, { signingSecret: "s" });
  assert.equal(out.allowPrivate, false);
  assert.deepEqual(
    out.channels.map((c) => [c.channel, c.runnable]),
    [
      ["C1", []],
      ["C2", ["a"]],
    ],
  );
});

test("editing a connection never carries its secrets", () => {
  const d = draftOf({
    id: "1",
    provider: "matrix",
    name: "Rooms",
    enabled: true,
    settings: { server: "https://matrix.example.com" },
    configured: ["asToken"],
    confirmIn: "chat",
    allowPrivate: false,
    addresses: ["203.0.113.7/32", "2001:db8::/32"],
    channels: [],
    endpoint: "/hooks/chatops/1",
    version: 3,
    lastEventAt: null,
    lastRefusedAt: null,
  });
  assert.deepEqual(d.secrets, {});
  assert.equal(d.version, 3);
  assert.equal(d.addresses, "203.0.113.7/32\n2001:db8::/32");
});

test("a platform that does not prove who asks confirms in the app", () => {
  const p = {
    name: "mattermost",
    label: "Mattermost",
    settings: ["server"],
    secrets: [],
    appOnly: true,
  };
  const d = {
    ...draftOf(),
    confirmIn: "chat" as const,
    addresses: " 203.0.113.7\n\n198.51.100.0/24, 2001:db8::1 ",
  };
  const out = body(d, p);
  assert.equal(out.confirmIn, "app");
  assert.deepEqual(out.addresses, [
    "203.0.113.7",
    "198.51.100.0/24",
    "2001:db8::1",
  ]);
  assert.equal(body(d, { ...p, appOnly: false }).confirmIn, "chat");
});

test("a chat link names the request it asks to confirm", () => {
  assert.equal(requestIn("#ChatOps?request=abc"), "abc");
  assert.equal(requestIn("#ChatOps"), "");
  assert.equal(requestIn("#Alerts?request=abc"), "");
});

test("every platform has setup steps", () => {
  for (const p of ["discord", "slack", "telegram", "mattermost", "matrix"])
    assert.ok(setupSteps(p, "https://wmi.example.com/hooks/chatops/1").length);
});
