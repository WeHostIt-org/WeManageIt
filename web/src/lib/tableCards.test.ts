import { assert, test } from "../modules/observe/lib/testing";
import { cleanLabel, headerLabels, isActionsLabel } from "./tableCards";

test("header labels spread over spanned columns", () => {
  assert.deepEqual(
    headerLabels([
      { text: "", span: 1 },
      { text: "Name", span: 1 },
      { text: "Usage", span: 2 },
      { text: "Actions", span: 1 },
    ]),
    ["", "Name", "Usage", "Usage", "Actions"],
  );
  assert.deepEqual(headerLabels([{ text: "A", span: 0 }]), ["A"]);
});

test("a label is the header's text on one line", () => {
  assert.equal(cleanLabel("  Last\n   run  "), "Last run");
});

test("an empty or Actions header marks the row actions", () => {
  assert.ok(isActionsLabel(""));
  assert.ok(isActionsLabel("ACTIONS"));
  assert.ok(isActionsLabel("Action"));
  assert.ok(!isActionsLabel("Last action"));
});
