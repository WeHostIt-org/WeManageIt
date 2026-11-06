import { assert, test } from "../observe/lib/testing";
import { accessLabels, flowAccess } from "./access";

test("a Developer edits and runs", () => {
  assert.deepEqual(flowAccess(true, "write"), {
    canWrite: true,
    canRun: true,
    note: "",
  });
});

test("an Operator runs a read-only Flow", () => {
  assert.deepEqual(flowAccess(true, "run"), {
    canWrite: false,
    canRun: true,
    note: "Read Only · You can run this Flow",
  });
});

test("a Viewer only views", () => {
  assert.deepEqual(flowAccess(true, "read"), {
    canWrite: false,
    canRun: false,
    note: "Read Only · You can view this Flow",
  });
});

test("a new Flow, or one without access, is editable", () => {
  assert.equal(flowAccess(false).canWrite, true);
  assert.equal(flowAccess(false, "read").canWrite, true);
  assert.equal(flowAccess(true).canWrite, true);
});

test("the list names each level", () => {
  assert.deepEqual(accessLabels, { read: "View", run: "Run", write: "Edit" });
});
