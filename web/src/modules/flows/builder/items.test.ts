import { assert, test } from "../../observe/lib/testing";
import {
  checkPinned,
  columns,
  delimitedRows,
  fieldExpression,
  fileURL,
  filesOf,
  fixedToExpression,
  insertAt,
  previewKind,
  schema,
  template,
  valueAt,
  type Item,
} from "./items";

const items: Item[] = [
  { json: { stack: { name: "pangolin", restarts: 4 }, "checked at": "x" } },
  { json: { stack: { name: "mailcow", tags: ["a"] }, extra: null } },
];

test("schema merges fields in first-seen order with the item's values", () => {
  const s = schema(items);
  assert.deepEqual(
    s.map((f) => f.path),
    [
      "stack",
      "stack.name",
      "stack.restarts",
      "checked at",
      "stack.tags",
      "stack.tags[0]",
      "extra",
    ],
  );
  const name = s.find((f) => f.path === "stack.name")!;
  assert.equal(name.value, "pangolin");
  assert.equal(name.depth, 1);
  assert.equal(name.access, ".stack.name");
  assert.equal(
    s.find((f) => f.path === "checked at")!.access,
    '["checked at"]',
  );
  // Fields the shown item lacks have no value.
  assert.ok(!("value" in s.find((f) => f.path === "stack.tags")!));
});

test("schema shows another item's values", () => {
  const s = schema(items, 1);
  assert.equal(s.find((f) => f.path === "stack.name")!.value, "mailcow");
  assert.equal(s[0].path, "stack");
  assert.equal(s.find((f) => f.path === "extra")!.type, "null");
});

test("columns flatten objects and keep lists whole", () => {
  const c = columns(items);
  assert.deepEqual(
    c.shown.map((f) => f.path),
    ["stack.name", "stack.restarts", "checked at", "stack.tags", "extra"],
  );
  assert.equal(columns(items, 2).more, 3);
});

test("valueAt follows access paths", () => {
  const json = items[0].json;
  assert.equal(valueAt(json, ".stack.name"), "pangolin");
  assert.equal(valueAt(json, '["checked at"]'), "x");
  assert.equal(valueAt(items[1].json, ".stack.tags[0]"), "a");
  assert.equal(valueAt(json, ".missing.deeper"), undefined);
});

test("field expressions name their source", () => {
  assert.equal(fieldExpression(".stack.name"), "$json.stack.name");
  assert.equal(
    fieldExpression('["checked at"]', 'List "Stacks"'),
    '$("List \\"Stacks\\"").item.json["checked at"]',
  );
  assert.equal(template("$json.a"), "{{ $json.a }}");
});

test("insertAt writes at the caret or over the selection", () => {
  assert.deepEqual(insertAt("Hi !", "{{ x }}", 3), {
    value: "Hi {{ x }}!",
    caret: 10,
  });
  assert.deepEqual(insertAt("Hi there", "you", 3, 8), {
    value: "Hi you",
    caret: 6,
  });
  assert.deepEqual(insertAt("ab", "c"), { value: "abc", caret: 3 });
});

test("fixed values start expressions", () => {
  assert.equal(fixedToExpression("text"), "text");
  assert.equal(fixedToExpression(5), "{{ 5 }}");
  assert.equal(fixedToExpression(true), "{{ true }}");
  assert.equal(fixedToExpression(undefined), "");
});

test("pinned data is a list of objects", () => {
  assert.deepEqual(checkPinned('[{"a":1},{"json":{"b":2}}]', 10), {
    items: [{ json: { a: 1 } }, { json: { b: 2 } }],
  });
  assert.ok("error" in checkPinned("{", 10));
  assert.ok("error" in checkPinned('{"a":1}', 10));
  assert.ok("error" in checkPinned("[1]", 10));
  assert.ok("error" in checkPinned("[{},{}]", 1));
});

test("filesOf lists each item's file references and skips other values", () => {
  const ref = { id: "f1", mimeType: "text/csv", fileName: "a.csv", size: 3 };
  const got = filesOf([
    { json: {} },
    { json: {}, binary: { data: ref, junk: "x", other: { ...ref, id: "f2" } } },
  ]);
  assert.deepEqual(
    got.map((f) => [f.item, f.name, f.ref.id]),
    [
      [1, "data", "f1"],
      [1, "other", "f2"],
    ],
  );
});

test("previewKind matches what Core serves inline", () => {
  assert.equal(previewKind("image/png"), "image");
  assert.equal(previewKind("image/svg+xml"), "text");
  assert.equal(previewKind("text/html; charset=utf-8"), "text");
  assert.equal(previewKind("application/vnd.api+json"), "text");
  assert.equal(previewKind("application/pdf"), "pdf");
  assert.equal(previewKind("audio/mpeg"), "audio");
  assert.equal(previewKind("application/zip"), "");
  assert.equal(previewKind("image/tiff"), "");
});

test("fileURL serves a run's files and a Flow's pinned ones", () => {
  const ref = { id: "f1", mimeType: "", fileName: "", size: 0 };
  assert.equal(fileURL(ref, { job: "j1" }), "/api/flow-runs/j1/files/f1");
  assert.equal(
    fileURL(ref, { flowId: "w1" }, true),
    "/api/flows/w1/pinned-files/f1?inline=1",
  );
});

test("delimitedRows reads quoted fields and stops at the limit", () => {
  assert.deepEqual(
    delimitedRows('a,b\n"x, y","say ""hi"""\r\n"two\nlines",3\n4,5', ",", 3),
    [
      ["a", "b"],
      ["x, y", 'say "hi"'],
      ["two\nlines", "3"],
    ],
  );
  assert.deepEqual(delimitedRows("a\tb\n1\t2", "\t", 10), [
    ["a", "b"],
    ["1", "2"],
  ]);
});
