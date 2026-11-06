import { assert, test } from "../observe/lib/testing";
import { multipartBody, splitFiles } from "./FormPage";

test("splitFiles takes file fields out of the form for inputs of their own", () => {
  const { rest, files } = splitFiles({
    type: "object",
    required: ["name", "report"],
    "x-wmi-order": ["report", "name"],
    properties: {
      name: { type: "string" },
      report: { type: "object", format: "file", title: "Report" },
    },
  });
  assert.deepEqual(Object.keys(rest.properties ?? {}), ["name"]);
  assert.deepEqual(rest.required, ["name"]);
  assert.deepEqual(rest["x-wmi-order"], ["name"]);
  assert.deepEqual(files, [
    { name: "report", title: "Report", description: undefined, required: true },
  ]);
  const plain = { type: "object" as const, properties: { a: {} } };
  assert.equal(splitFiles(plain).rest, plain);
});

test("multipartBody sends text as it is and other values as JSON", () => {
  const body = multipartBody(
    { note: "7", count: 3, ok: true, tags: ["a"], skip: undefined },
    { report: new File(["x,y"], "r.csv", { type: "text/csv" }) },
  );
  assert.equal(body.get("note"), "7");
  assert.equal(body.get("count"), "3");
  assert.equal(body.get("ok"), "true");
  assert.equal(body.get("tags"), '["a"]');
  assert.equal(body.has("skip"), false);
  assert.equal((body.get("report") as File).name, "r.csv");
});
