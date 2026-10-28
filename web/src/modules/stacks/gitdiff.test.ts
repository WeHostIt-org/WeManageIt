import { assert, test } from "../observe/lib/testing";
import { diffLines } from "./gitdiff";

const kinds = (d: ReturnType<typeof diffLines>) =>
  d?.map((l) => l.kind + l.text).join("|");

test("line diff between the deployed and latest file", () => {
  assert.equal(kinds(diffLines("a\nb\nc", "a\nB\nc")), " a|-b|+B| c");
  assert.equal(kinds(diffLines("a\nb", "a\nb\nc")), " a| b|+c");
  assert.equal(kinds(diffLines("a\nb\nc", "a\nc")), " a|-b| c");
  assert.equal(kinds(diffLines("", "x")), "-|+x");
});

test("files too large to compare", () => {
  assert.equal(diffLines("x\n".repeat(5000), "y\n".repeat(5000)), null);
});
