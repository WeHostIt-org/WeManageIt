import { assert, test } from "../observe/lib/testing";
import { draftText } from "./AIHelpers";

test("an AI reply draft is placed once, then cleared", () => {
  assert.equal(draftText({ text: "Hello", n: 1 }), "Hello");
  // After use the issue page clears it to null: nothing comes back.
  assert.equal(draftText(null), null);
  assert.equal(draftText(undefined), null);
  assert.equal(draftText({ text: "  ", n: 2 }), null);
});
