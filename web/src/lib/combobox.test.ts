import { assert, test } from "../modules/observe/lib/testing";
import { matching, matchParts, menuPlace } from "./combobox";

const view = { width: 1000, height: 800 };

test("a list goes under its box, as wide as it", () => {
  assert.deepEqual(
    menuPlace({ left: 100, top: 100, bottom: 140, width: 400 }, view),
    { left: 100, width: 400, maxHeight: 320, top: 144 },
  );
});

test("a list goes over a box near the bottom", () => {
  const p = menuPlace({ left: 100, top: 700, bottom: 740, width: 400 }, view);
  assert.equal(p.bottom, 104);
  assert.equal(p.top, undefined);
});

test("a narrow box's list is wider, and stays in the window", () => {
  const p = menuPlace({ left: 900, top: 100, bottom: 140, width: 80 }, view);
  assert.deepEqual([p.left, p.width], [712, 280]);
  const phone = menuPlace(
    { left: 20, top: 100, bottom: 140, width: 80 },
    { width: 240, height: 800 },
  );
  assert.deepEqual([phone.left, phone.width], [8, 224]);
});

test("a match is found whatever its case", () => {
  assert.deepEqual(matchParts("Payments Page", " pay "), [
    "",
    "Pay",
    "ments Page",
  ]);
  assert.deepEqual(matchParts("Payments", "x"), ["Payments", "", ""]);
  assert.deepEqual(matchParts("Payments", ""), ["Payments", "", ""]);
});

test("options that start with the text come first", () => {
  const all = ["In Review", "Review", "Done"].map((label) => ({ label }));
  assert.deepEqual(
    matching(all, "rev").map((o) => o.label),
    ["Review", "In Review"],
  );
  assert.equal(matching(all, " "), all);
});
