import { renderToStaticMarkup } from "react-dom/server";
import { assert, test } from "../observe/lib/testing";
import { split, type Exposure } from "./Exposure";
import { Changes, Deliveries } from "./Files";
import {
  chainOf,
  parseValues,
  releaseVersions,
  toSave,
  valuesText,
  type Assignment,
  type TreeFile,
} from "./files-model";
import { steps } from "./MasterKey";

const file: TreeFile = {
  path: "conf/app.conf",
  mode: "0400",
  sensitive: false,
  hidden: false,
  content: "a",
};

test("values are read one a line and written back in order", () => {
  assert.deepEqual(parseValues("PORT=80\n\nURL=a=b\n"), {
    PORT: "80",
    URL: "a=b",
  });
  assert.equal(valuesText({ URL: "a=b", PORT: "80" }), "PORT=80\nURL=a=b");
  for (const bad of ["PORT", "=x", "1A=x", "A=1\nA=2"])
    assert.throws(() => parseValues(bad));
});

test("a sensitive file keeps its content until a new one is typed", () => {
  assert.equal(toSave(file).keep, false);
  assert.equal(toSave({ ...file, sensitive: true, content: "" }).keep, true);
  assert.equal(
    toSave({ ...file, sensitive: true, content: "", fresh: true }).keep,
    false,
  );
  assert.equal(toSave({ ...file, sensitive: true }).keep, false);
});

test("a release names the tree and its parents", () => {
  const trees = [
    { id: "b", parentId: "a", version: 3 },
    { id: "a", parentId: "", version: 2 },
    { id: "c", parentId: "a", version: 9 },
  ];
  assert.deepEqual(releaseVersions(chainOf(trees, "b")), { a: 2, b: 3 });
});

test("sensitive content is not compared on the page", () => {
  const html = renderToStaticMarkup(
    <Changes
      list={[
        { path: "k", what: "changed", before: "", after: "", masked: true },
        { path: "c", what: "added", before: "", after: "x=1", masked: false },
      ]}
    />,
  );
  assert.ok(html.includes("The content is sensitive and is not shown."));
  assert.ok(html.includes('aria-label="c after"'));
});

test("a delivery says what went wrong, drifted and can swap", () => {
  const html = renderToStaticMarkup(
    <Deliveries
      a={
        {
          folder: "shop",
          deliveries: [
            {
              serverId: "e1",
              server: "web-1",
              state: "failed",
              digest: "",
              versions: "",
              path: "",
              message: "The agent does not take config files.",
              swap: true,
              deliveredAt: null,
              checkedAt: "2026-01-01T00:00:00Z",
              driftAt: "2026-01-01T00:00:00Z",
            },
          ],
        } as unknown as Assignment
      }
    />,
  );
  for (const want of [
    "Not Delivered",
    "does not take config files",
    "put right",
    "(swap)",
    "Never",
  ])
    assert.ok(html.includes(want), want);
});

test("exposures are split into places to clean and bound containers", () => {
  const at = { firstSeen: "", seenAt: "", serverId: "e1", coarse: false };
  const items: Exposure[] = [
    {
      ...at,
      secretId: "1",
      secretName: "A",
      kind: "env",
      place: "shop",
      detail: "A",
      bound: true,
    },
    {
      ...at,
      secretId: "2",
      secretName: "B",
      kind: "env",
      place: "shop",
      detail: "B",
      bound: true,
    },
    {
      ...at,
      secretId: "1",
      secretName: "A",
      kind: "git",
      place: "repo",
      detail: ".env",
      bound: false,
    },
  ];
  // One without its variable, for somebody who may not reveal it alone.
  items.push({ ...items[0], secretId: "3", detail: "", coarse: true });
  const out = split(items);
  assert.deepEqual(
    out.inspect.map((x) => x.names),
    [["A", "B"]],
  );
  assert.deepEqual(
    out.outside.map((x) => x.place),
    ["repo"],
  );
  assert.deepEqual(
    out.inspect.map((x) => x.names),
    [["A", "B"]],
  );
});

test("a master key can be left until it is committed", () => {
  const m = { available: true, needsFile: "" };
  assert.deepEqual(steps({ ...m, phase: "idle" }), ["prepare"]);
  assert.deepEqual(steps({ ...m, available: false, phase: "idle" }), []);
  assert.deepEqual(steps({ ...m, phase: "prepared" }), ["start", "revert"]);
  assert.deepEqual(steps({ ...m, phase: "running" }), ["revert"]);
  assert.deepEqual(steps({ ...m, phase: "verified" }), ["commit", "revert"]);
  assert.deepEqual(steps({ ...m, phase: "reverting" }), []);
});
