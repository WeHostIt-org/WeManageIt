import { assert, test } from "../observe/lib/testing";
import { edited } from "./ProjectScope";

test("a choice put back is no change, in whatever order", () => {
  const saved = { created: ["lead", "watchers"], resolved: [] };
  assert.equal(
    edited({ resolved: [], created: ["watchers", "lead"] }, saved),
    false,
  );
  assert.equal(edited({ ...saved, created: ["lead"] }, saved), true);
});

test("a value inside a list counts", () => {
  const rule = { event: "merged", statusId: "s1" };
  assert.equal(edited([{ ...rule }], [rule]), false);
  assert.equal(edited([{ ...rule, statusId: "s2" }], [rule]), true);
});
