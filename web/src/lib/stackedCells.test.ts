import { assert, test } from "../modules/observe/lib/testing";
import {
  isShown,
  joinShown,
  mergedSort,
  middleTruncate,
  nextSort,
  stackLines,
} from "./stackedCells";

test("a line shows only when it has a value", () => {
  for (const v of [null, undefined, false, "", "  ", "—", "-", [], [""]])
    assert.equal(isShown(v), false, JSON.stringify(v));
  for (const v of [0, "0", "nginx", ["a"], true]) assert.ok(isShown(v));
});

test("stacked lines keep their order and drop empty ones", () => {
  const lines = stackLines([
    { label: "ID", value: "abc" },
    null,
    false,
    { label: "Image", value: "" },
    { label: "Path", value: "/srv/app", truncate: true },
    undefined,
  ]);
  assert.deepEqual(
    lines.map((l) => l.label),
    ["ID", "Path"],
  );
  assert.deepEqual(stackLines(undefined), []);
});

test("short facts join with a middle dot", () => {
  assert.equal(
    joinShown(["local", null, "anonymous", ""]),
    "local · anonymous",
  );
  assert.equal(joinShown([]), "");
  assert.equal(joinShown(["a", "b"], ", "), "a, b");
});

test("a long identifier keeps both ends", () => {
  const id = "sha256:" + "0123456789abcdef".repeat(4);
  const short = middleTruncate(id, 20);
  assert.equal(Array.from(short).length, 20);
  assert.ok(short.startsWith("sha256:01"));
  assert.ok(short.endsWith("cdef"));
  assert.ok(short.includes("…"));
  assert.equal(middleTruncate("short", 20), "short");
  assert.equal(middleTruncate(id, 3), id);
});

test("a merged header reports the order of its sorted field", () => {
  const fields = [
    { field: "created", label: "Created" },
    { field: "updated", label: "Updated" },
  ] as const;
  assert.equal(
    mergedSort([...fields], { field: "updated", desc: true }),
    "descending",
  );
  assert.equal(
    mergedSort([...fields], { field: "created", desc: false }),
    "ascending",
  );
  assert.equal(
    mergedSort<string>([...fields], { field: "name", desc: false }),
    "none",
  );
});

test("choosing a sort field flips it or starts ascending", () => {
  assert.deepEqual(nextSort("a", { field: "a", desc: false }), {
    field: "a",
    desc: true,
  });
  assert.deepEqual(nextSort("b", { field: "a", desc: true }), {
    field: "b",
    desc: false,
  });
});
