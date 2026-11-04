import { assert, test } from "../observe/lib/testing";
import { matches } from "../../lib/live";
import { restrictions } from "../environments/Restrictions";
import { connectAsAllows, matchLabels, useForLabels } from "./types";

test("connectAsAllows follows the connection's Connect As", () => {
  assert.equal(connectAsAllows("user", "user"), true);
  assert.equal(connectAsAllows("user", "wemanageit"), false);
  assert.equal(connectAsAllows("wemanageit", "wemanageit"), true);
  assert.equal(connectAsAllows("both", "user"), true);
  assert.equal(connectAsAllows("both", "wemanageit"), true);
});

test("Teleport views refetch on the changes Core publishes", () => {
  // Core publishes background changes under these paths; the Settings
  // card, Nodes dialog, Server card and Approval notice listen for them.
  for (const [key, changed] of [
    ["api:/teleport/connections", "api:/teleport/connections/c1"],
    ["api:/teleport/connections", "api:/teleport/connections/c1/nodes/n1"],
    [
      "api:/teleport/connections/c1/rules",
      "api:/teleport/connections/c1/rules",
    ],
    ["api:/servers/s1/teleport", "api:/servers/s1/teleport"],
    ["api:/approvals", "api:/approvals/a1/approve"],
  ])
    assert.equal(matches(key, changed), true, key + " covers " + changed);
  assert.equal(
    matches("api:/servers/s1/teleport", "api:/servers/s2/teleport"),
    false,
  );
});

test("labels are Title Case and cover every value", () => {
  assert.deepEqual(
    useForLabels.map(([k]) => k),
    ["servers", "terminals", "requests", "events"],
  );
  for (const [, label] of useForLabels)
    assert.equal(label[0], label[0].toUpperCase());
  assert.equal(Object.keys(matchLabels).length, 6);
});

test("Server restrictions offer host shells and Teleport terminals", () => {
  const keys = restrictions.map(([k]) => k);
  assert.ok(keys.includes("denyHostShells"));
  assert.ok(keys.includes("denyTeleport"));
});
