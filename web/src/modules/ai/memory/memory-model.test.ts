import { assert, test } from "../../observe/lib/testing";
import { matches, readText, sourceText, type Memory } from "./memory-model";

const m = (x: Partial<Memory>): Memory => ({
  id: "1",
  text: "Prefers Compose files",
  shared: false,
  state: "on",
  createdAt: "2026-12-28T10:00:00Z",
  ...x,
});

test("where a memory came from", () => {
  assert.equal(sourceText(m({}), "today"), "You added this, today");
  assert.equal(
    sourceText(m({ from: "Clean up staging" }), "today"),
    "From “Clean up staging”, today",
  );
  const shared = { shared: true, addedBy: "priya", approvedBy: "dana" };
  assert.equal(
    sourceText(m({ ...shared, state: "asking", approvedBy: "" }), "today"),
    "Suggested by priya, today",
  );
  assert.equal(
    sourceText(m(shared), "today"),
    "Suggested by priya, approved by dana, today",
  );
  assert.equal(
    sourceText(m({ ...shared, addedBy: "dana" }), "today"),
    "Added by dana, today",
  );
});

test("what a reply read", () => {
  const own = m({});
  const shared = m({ shared: true });
  assert.equal(
    readText([own, own, shared]),
    "Read 2 Memories and 1 Shared Memory",
  );
  assert.equal(readText([own]), "Read 1 Memory");
  assert.equal(readText([shared, shared]), "Read 2 Shared Memories");
});

test("search looks at the text and where it came from", () => {
  assert.ok(matches(m({}), " compose "));
  assert.ok(matches(m({ from: "Shop" }), "shop"));
  assert.ok(!matches(m({}), "swarm"));
});
