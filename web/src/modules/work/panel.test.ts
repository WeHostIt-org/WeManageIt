import { assert, test } from "../observe/lib/testing";
import { besideOf, hashWith, linkedIssue, usualPanel } from "./panel";

test("the issue beside a page is added to an address and taken out of it", () => {
  const board = "#work-project/SHOP/board?board=b1";
  const open = hashWith(board, { issue: "SHOP-3" });
  assert.equal(open, board + "&issue=SHOP-3");
  assert.equal(besideOf(open), "SHOP-3");
  assert.equal(hashWith(open, { issue: "" }), board);
  assert.equal(
    hashWith("#work-project/SHOP/list", { issue: "" }),
    "#work-project/SHOP/list",
  );
});

test("the issue beside a page is only ever an issue's key", () => {
  assert.equal(besideOf("#work-project/SHOP/board?issue=../../x"), "");
  assert.equal(besideOf("#work-project/SHOP/board"), "");
});

test("the issue beside a page opens from an issue's own link and no other", () => {
  assert.equal(linkedIssue("#work/SHOP-12"), "SHOP-12");
  assert.equal(linkedIssue("#work/SHOP-12?x=1"), "");
  assert.equal(linkedIssue("#work-project/SHOP"), "");
  assert.equal(linkedIssue(null), "");
});

test("a panel nobody resized is a third of the page, within limits", () => {
  assert.equal(usualPanel(1400), 34);
  assert.equal(usualPanel(1000), 40.8);
  assert.equal(usualPanel(2000), 28);
  assert.equal(usualPanel(0), 34);
});
