import { assert, test } from "../observe/lib/testing";
import { branchName } from "./model";
import { shortcutOf } from "./shortcuts";
import { neighbours } from "./board";

const press = (key: string, more = {}) => ({
  key,
  ctrlKey: false,
  metaKey: false,
  altKey: false,
  defaultPrevented: false,
  isComposing: false,
  ...more,
});

test("shortcuts run on a bare key only", () => {
  let ran = 0;
  const keys = { c: () => ran++, a: undefined };
  shortcutOf(press("c"), keys, false)?.();
  shortcutOf(press("C"), keys, false)?.();
  assert.equal(ran, 2);
  for (const e of [
    press("c", { ctrlKey: true }),
    press("c", { metaKey: true }),
    press("c", { altKey: true }),
    press("c", { defaultPrevented: true }),
    press("c", { isComposing: true }),
    press("Enter"),
    press("a"),
    press("x"),
  ])
    assert.equal(shortcutOf(e, keys, false), undefined);
  assert.equal(shortcutOf(press("c"), keys, true), undefined);
});

test("a branch name is the key and plain words", () => {
  assert.equal(
    branchName("ONE-7", "Fix: Café's menu (again)!"),
    "ONE-7-fix-cafe-s-menu-again",
  );
  assert.equal(branchName("ONE-7", "..."), "ONE-7");
});

test("a card ranks beside cards of its own project", () => {
  const list = ["TWO-1", "ONE-1", "TWO-2", "ONE-2"].map((key) => ({ key }));
  assert.deepEqual(neighbours("ONE-9", list, 0), {
    before: "ONE-1",
    after: "",
  });
  assert.deepEqual(neighbours("ONE-9", list, 2), {
    before: "ONE-2",
    after: "",
  });
  assert.deepEqual(neighbours("ONE-9", list, 4), {
    before: "",
    after: "ONE-2",
  });
  assert.deepEqual(neighbours("SIX-9", list, 1), { before: "", after: "" });
});
