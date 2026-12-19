import { assert, test } from "../observe/lib/testing";
import {
  childrenOf,
  docsHash,
  dropFor,
  linkTarget,
  resolvePath,
  routeFromHash,
  slugify,
  type TreeNode,
} from "./model";
import {
  diffLines,
  diffStats,
  hasConflictMarkers,
  hunks,
  merge3,
} from "./diff";

test("hashes round-trip", () => {
  assert.deepEqual(routeFromHash("#docs/"), { kind: "spaces" });
  assert.deepEqual(routeFromHash("#docs/ops/a/b?h=ports"), {
    kind: "space",
    space: "ops",
    path: "a/b",
    heading: "ports",
  });
  assert.equal(docsHash("ops", "a/b", "x y"), "#docs/ops/a/b?h=x%20y");
  assert.deepEqual(routeFromHash("#docs/%E0%A4%A"), { kind: "spaces" });
});

test("relative paths resolve like folders", () => {
  assert.equal(resolvePath("a/b/c", "d"), "a/b/d");
  assert.equal(resolvePath("a/b/c", "./d"), "a/b/c/d");
  assert.equal(resolvePath("a/b/c", "../d"), "a/d");
  assert.equal(resolvePath("a/b/c", "/d.md"), "d");
  assert.equal(resolvePath("a", "../../x"), null);
});

test("link schemes are limited", () => {
  assert.equal(linkTarget("javascript:alert(1)", "").kind, "blocked");
  assert.equal(linkTarget(" JAVASCRIPT:x", "").kind, "blocked");
  assert.equal(linkTarget("java\nscript:x", "").kind, "blocked");
  assert.equal(linkTarget("data:text/html,x", "").kind, "blocked");
  assert.equal(linkTarget("//evil.example", "").kind, "blocked");
  assert.equal(linkTarget("https://", "").kind, "blocked");
  assert.equal(linkTarget("https://ok.example", "").kind, "external");
  assert.equal(linkTarget("mailto:a@example.com", "").kind, "external");
  assert.equal(linkTarget("#top", "a").kind, "heading");
  assert.deepEqual(linkTarget("b#x", "a/c"), {
    kind: "page",
    path: "a/b",
    heading: "x",
  });
});

test("slugs match Core's", () => {
  assert.equal(slugify("Backups & Restores"), "backups-restores");
  assert.equal(slugify("Straße über Café"), "strasse-uber-cafe");
  assert.equal(slugify("!!!"), "page");
});

const nodes: TreeNode[] = [
  { id: "a", title: "A", slug: "a", path: "a", position: 0, access: "edit" },
  { id: "b", title: "B", slug: "b", path: "b", position: 1, access: "edit" },
  {
    id: "c",
    parentId: "a",
    title: "C",
    slug: "c",
    path: "a/c",
    position: 0,
    access: "edit",
  },
];

test("drops place pages and never under themselves", () => {
  assert.deepEqual(dropFor(nodes, "b", "a", "before"), {
    parentId: "",
    position: 0,
  });
  assert.deepEqual(dropFor(nodes, "b", "a", "inside"), {
    parentId: "a",
    position: 1,
  });
  assert.deepEqual(dropFor(nodes, "b", "c", "after"), {
    parentId: "a",
    position: 1,
  });
  assert.equal(dropFor(nodes, "a", "c", "inside"), null);
  assert.equal(dropFor(nodes, "a", "a", "after"), null);
  assert.deepEqual(
    childrenOf(nodes)
      .get("")
      ?.map((n) => n.id),
    ["a", "b"],
  );
});

test("line diffs find the change", () => {
  const d = diffLines("a\nb\nc", "a\nB\nc\nd");
  assert.deepEqual(diffStats(d), { added: 2, removed: 1 });
  assert.deepEqual(
    d.map((l) => l.kind + l.text),
    ["samea", "delb", "addB", "samec", "addd"],
  );
  const many = Array.from({ length: 40 }, (_, i) => "l" + i).join("\n");
  const h = hunks(diffLines(many, many.replace("l20", "x")));
  assert.equal(h.length, 1);
  assert.equal(h[0].skipped, 17);
});

test("merges keep both sides' changes", () => {
  const base = "one\ntwo\nthree\nfour";
  const m = merge3(base, "ONE\ntwo\nthree\nfour", "one\ntwo\nthree\nFOUR");
  assert.deepEqual(m, { clean: true, text: "ONE\ntwo\nthree\nFOUR" });
  assert.deepEqual(merge3(base, base, "x"), { clean: true, text: "x" });
  assert.deepEqual(merge3(base, "y", base), { clean: true, text: "y" });
  // Both added at the end, differently: a conflict, never a silent loss.
  const c = merge3(base, base + "\nmine", base + "\ntheirs");
  assert.equal(c.clean, false);
  assert.match(c.text, /mine/);
  assert.match(c.text, /theirs/);
  assert.ok(hasConflictMarkers(c.text));
  // The same change on both sides is no conflict.
  assert.deepEqual(merge3(base, "one\n2\nthree\nfour", "one\n2\nthree\nfour"), {
    clean: true,
    text: "one\n2\nthree\nfour",
  });
  const same = merge3(base, "one\nTWO\nthree\nfour", "one\nZWEI\nthree\nfour");
  assert.equal(same.clean, false);
  assert.ok(!hasConflictMarkers("plain\ntext"));
});
