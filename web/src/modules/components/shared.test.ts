import { assert, test } from "../observe/lib/testing";
import { compared, matching, type Card } from "./shared";

const card = (over: Partial<Card>): Card => ({
  id: "builtin.a",
  kind: "script",
  name: "CSV to Table",
  title: "CSV to Table",
  description: "Loads a file",
  detail: "TypeScript",
  version: "1.0",
  asks: [],
  ...over,
});

test("components are found by words, kind and source", () => {
  const cards = [
    card({}),
    card({
      id: "s1.b",
      kind: "flow",
      name: "Approve",
      title: "Approve",
      asks: ["Orders database"],
    }),
  ];
  const ids = (f: Parameters<typeof matching>[1]) =>
    matching(cards, f).map((c) => c.id);
  assert.deepEqual(ids({}), ["builtin.a", "s1.b"]);
  assert.deepEqual(ids({ text: "table CSV" }), ["builtin.a"]);
  assert.deepEqual(ids({ text: "orders" }), ["s1.b"]);
  assert.deepEqual(ids({ kind: "flow" }), ["s1.b"]);
  assert.deepEqual(ids({ source: "builtin" }), ["builtin.a"]);
});

test("a version's changed files come first, with those it drops", () => {
  const f = (name: string, text: string) => ({ name, language: "css", text });
  const pairs = compared({
    files: [f("a", "1"), f("b", "2"), f("c", "3")],
    previous: [f("a", "1"), f("b", "1"), f("d", "4")],
  });
  assert.deepEqual(
    pairs.map((p) => [p.name, p.state, p.before, p.after]),
    [
      ["b", "changed", "1", "2"],
      ["c", "added", "", "3"],
      ["d", "removed", "4", ""],
      ["a", "same", "1", "1"],
    ],
  );
});
