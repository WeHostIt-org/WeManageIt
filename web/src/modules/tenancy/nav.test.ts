import { assert, test } from "../observe/lib/testing";
import { pageAt, tenantGroups, visibleGroups } from "./nav";
import { matchPages } from "./search";

const ids = (sections: string[] | undefined, support = false) =>
  visibleGroups(sections, support).flatMap((g) => g.pages.map((p) => p.id));

test("each page is in one group once", () => {
  const all = tenantGroups.flatMap((g) => g.pages.map((p) => p.id));
  assert.equal(new Set(all).size, all.length);
});

test("a person whose sections cannot be read still reaches their account", () => {
  assert.deepEqual(ids(undefined), ["overview", "welcome", "account"]);
});

test("a hidden section takes its pages, and an empty group goes", () => {
  assert.deepEqual(ids(["tenant/logs", "tenant/members"]), [
    "overview",
    "welcome",
    "metrics",
    "logs",
    "members",
    "account",
  ]);
  assert.deepEqual(
    visibleGroups(["tenant/members"], false).map((g) => g.label),
    ["Home", "People & Access"],
  );
});

test("support access has no account page", () => {
  assert.equal(ids(["tenant/members"], true).includes("account"), false);
});

test("a page's plain address and a search result's open it", () => {
  assert.equal(pageAt("#tenant/usage"), "usage");
  assert.equal(pageAt("#tenant/servers?server=1"), "servers");
  assert.equal(pageAt("#Errors?issue=1"), "errors");
  assert.equal(pageAt("#incident/4"), "oncall");
  assert.equal(pageAt("#other"), undefined);
});

test("pages match by every word, those that start with it first", () => {
  const pages = tenantGroups.flatMap((g) => g.pages);
  const found = (q: string) => matchPages(pages, q).map((p) => p.id);
  assert.deepEqual(found("se"), ["servers", "secrets", "policy", "sections"]);
  assert.deepEqual(found("key api"), ["api-keys"]);
  assert.deepEqual(found("  "), []);
});
