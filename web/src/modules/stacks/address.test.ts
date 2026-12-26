import { assert, test } from "../observe/lib/testing";
import { filtersOf, onStacksPage, stackOf, stacksHash } from "./address";

test("the address keeps the open Stack beside the filters", () => {
  assert.equal(stacksHash(), "#Compose%20stacks");
  assert.equal(stacksHash("k 1"), "#Compose%20stacks?stack=k%201");
  const filters = { ...filtersOf(""), text: "shop", updates: true };
  const hash = stacksHash("k1", filters);
  assert.equal(stackOf(hash), "k1");
  assert.deepEqual(filtersOf(hash), filters);
  assert.equal(stackOf(stacksHash("", filters)), "");
});

test("another page's address names no Stack", () => {
  assert.equal(stackOf("#Executions?stack=k1"), "");
  assert.equal(stackOf("#stack/k1/overview"), "");
  assert.equal(filtersOf("#Executions?q=x").text, "");
  assert.ok(!onStacksPage("#stack/k1/overview"));
  assert.ok(onStacksPage("#Compose%20stacks?stack=k1"));
});
