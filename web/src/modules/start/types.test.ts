import { assert, test } from "../observe/lib/testing";
import { widgetsOf } from "./dialogs";
import { matches, move, moveTile, statusWords, target } from "./types";

const tile = (id: string, title = id) => ({
  id,
  title,
  url: "https://" + id + ".example.com",
  note: "",
  icon: "",
  monitorId: "",
});

test("a tile opens web addresses and own pages, never a script", () => {
  assert.deepEqual(target("https://wiki.example.com"), {
    href: "https://wiki.example.com/",
    outside: true,
  });
  assert.deepEqual(target("#Monitors"), { href: "#Monitors", outside: false });
  for (const bad of [
    "javascript:alert(1)",
    "JAVASCRIPT:alert(1)",
    "data:text/html,x",
    "//evil.example.com",
    "#<img>",
    "",
  ])
    assert.equal(target(bad), undefined, bad);
});

test("moves keep every tile", () => {
  assert.deepEqual(move([1, 2, 3], 0, 2), [2, 3, 1]);
  assert.deepEqual(move([1, 2, 3], 0, -1), [1, 2, 3]);
  const groups = [
    { name: "A", tiles: [tile("a"), tile("b")] },
    { name: "B", tiles: [tile("c")] },
  ];
  const ids = (g: typeof groups) => g.map((x) => x.tiles.map((t) => t.id));
  assert.deepEqual(ids(moveTile(groups, "a", 1, 0)), [["b"], ["a", "c"]]);
  assert.deepEqual(ids(moveTile(groups, "a", 0, 1)), [["b", "a"], ["c"]]);
  assert.deepEqual(ids(moveTile(groups, "a", 9, 0)), [["a", "b"], ["c"]]);
});

test("states are words, and an unread one is not known", () => {
  assert.equal(statusWords("up")[1], "Up");
  assert.equal(statusWords("")[1], "Not Known");
  assert.equal(statusWords("anything")[0], "unknown");
});

test("search looks at titles and notes", () => {
  assert.equal(matches({ ...tile("x", "Wiki"), note: "Team" }, " team "), true);
  assert.equal(matches(tile("x", "Wiki"), "mail"), false);
});

test("widgets keep their titles, with the announcement first", () => {
  const before = [{ kind: "alerts" as const, title: "Now", text: "" }];
  assert.deepEqual(widgetsOf(before, ["backups", "alerts"], " Hello "), [
    { kind: "announcement", title: "", text: "Hello" },
    { kind: "alerts", title: "Now", text: "" },
    { kind: "backups", title: "", text: "" },
  ]);
});
