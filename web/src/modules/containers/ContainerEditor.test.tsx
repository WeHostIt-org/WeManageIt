import { assert, test } from "../observe/lib/testing";
import { bindingLine, unconfirmedText } from "./ContainerEditor";

test("a line under Shared Values names a shared value or a backend's address", () => {
  assert.deepEqual(bindingLine("TOKEN = SHOP_TOKEN"), ["TOKEN", "SHOP_TOKEN"]);
  assert.deepEqual(bindingLine("TOKEN=bao://default/kv/app#token"), [
    "TOKEN",
    "bao://default/kv/app#token",
  ]);
  for (const bad of [
    "TOKEN",
    "=A",
    "BAD-KEY=A",
    "TOKEN=",
    "TOKEN=a b",
    "A=B=C",
  ])
    assert.equal(bindingLine(bad), null, bad);
});

test("what only a label names is pointed out, with what to do", () => {
  const text = unconfirmedText(["A", "B"]);
  assert.match(text, /for A, B\./);
  assert.match(text, /save to confirm/);
});
