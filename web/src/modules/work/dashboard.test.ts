import { assert, test } from "../observe/lib/testing";
import { columnsOf, placeGadget, slices, stepGadget } from "./dashboard";
import type { Gadget } from "./model";

const list = (s: string) =>
  s.split(" ").map((x) => ({ id: x[0], column: Number(x[1]) }) as Gadget);
const shown = (g: Gadget[] | null, layout = "2") =>
  g &&
  columnsOf(g, layout)
    .map((c) => c.map((x) => x.id).join(""))
    .join("|");

test("gadgets stand in the layout's columns", () => {
  const g = list("a0 b1 c0 d2");
  assert.equal(shown(g, "3"), "ac|b|d");
  assert.equal(shown(g, "left"), "ac|bd");
  assert.equal(shown(g, ""), "abcd");
});

test("a gadget is dropped before another or last", () => {
  const g = list("a0 b1 c0 d1");
  assert.equal(shown(placeGadget(g, "a", 1, "d")), "c|bad");
  assert.equal(shown(placeGadget(g, "b", 0)), "acb|d");
  assert.equal(placeGadget(g, "a", 0, "a"), g);
});

test("arrow keys move a gadget", () => {
  const g = list("a0 b1 c0 d1");
  assert.equal(shown(stepGadget(g, "2", "c", "ArrowUp")), "ca|bd");
  assert.equal(shown(stepGadget(g, "2", "a", "ArrowDown")), "ca|bd");
  assert.equal(shown(stepGadget(g, "2", "c", "ArrowRight")), "a|bcd");
  assert.equal(stepGadget(g, "2", "a", "ArrowLeft"), null);
  assert.equal(stepGadget(g, "2", "a", "ArrowUp"), null);
  assert.equal(shown(stepGadget(g, "", "a", "ArrowDown"), ""), "bacd");
});

test("a pie folds its small groups", () => {
  const s = slices(
    ["a", "b", "c", "d", "e", "f", "g", "h", "i"],
    [9, 8, 7, 6, 5, 4, 3, 2, 0],
  );
  assert.equal(s.length, 7);
  assert.deepEqual(s[6], { label: "Other", value: 5 });
});
