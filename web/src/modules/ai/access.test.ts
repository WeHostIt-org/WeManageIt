import { assert, test } from "../observe/lib/testing";
import {
  byDomain,
  clientConfig,
  clientGuides,
  clientState,
  parseList,
  scopeText,
  tiersFor,
} from "./access";

test("the act tier needs the right and the policy", () => {
  assert.deepEqual(tiersFor(false, true), ["read", "propose"]);
  assert.deepEqual(tiersFor(true, false), ["read", "propose"]);
  assert.deepEqual(tiersFor(true, true), ["read", "propose", "act"]);
});

test("client configurations carry the endpoint and key", () => {
  const url = "https://wmi.example.com/api/mcp";
  for (const g of clientGuides) {
    const c = clientConfig(g.id, url, "wmik_test");
    assert.ok(c.includes(url), g.id);
    if (!g.oauth) assert.ok(c.includes("Bearer wmik_test"), g.id);
    else assert.equal(c, url);
  }
  // JSON configurations parse.
  for (const id of ["cursor", "vscode", "gemini-cli"])
    JSON.parse(clientConfig(id, url, "k"));
  // Without a key, a placeholder, never an empty header.
  assert.ok(clientConfig("cursor", url).includes("<your AI key>"));
});

test("lists and scopes read as words", () => {
  assert.deepEqual(parseList("203.0.113.7, 10.0.0.0/8\n10.0.0.0/8"), [
    "203.0.113.7",
    "10.0.0.0/8",
  ]);
  assert.equal(scopeText([], "All"), "All");
  assert.equal(
    scopeText(["logs"], "All", [{ Name: "logs", Title: "Logs" }]),
    "Logs",
  );
  assert.equal(clientState("revoked").text, "Revoked");
});

test("tools group by domain in the domains' order", () => {
  const groups = byDomain(
    [
      {
        name: "b",
        title: "",
        description: "",
        domain: "logs",
        tier: "read",
        node: "",
        allowed: true,
      },
      {
        name: "a",
        title: "",
        description: "",
        domain: "alerts",
        tier: "read",
        node: "",
        allowed: false,
      },
    ],
    [
      { Name: "alerts", Title: "Alerts" },
      { Name: "logs", Title: "Logs" },
      { Name: "cost", Title: "Cost" },
    ],
  );
  assert.deepEqual(
    groups.map((g) => g.domain.Name),
    ["alerts", "logs"],
  );
});
