import { assert, test } from "../modules/observe/lib/testing";
import { hasUnsaved, leave, setLeaveGuard } from "./leave-guard";

test("with nothing unsaved, leaving goes at once", () => {
  let went = 0;
  leave(() => went++);
  const remove = setLeaveGuard({
    dirty: () => [],
    ask: () => assert.ok(false, "asked"),
  });
  leave(() => went++);
  remove();
  assert.equal(went, 2);
});

test("unsaved changes ask; Stay keeps the view, Discard goes", () => {
  let asked: string[] = [],
    choose: { proceed: () => void; stay: () => void } | null = null;
  const remove = setLeaveGuard({
    dirty: () => ["Mail Server", "Container Access"],
    ask: (names, proceed, stay) => {
      asked = names;
      choose = { proceed, stay };
    },
  });
  assert.ok(hasUnsaved());
  let went = 0,
    stayed = 0;
  leave(
    () => went++,
    () => stayed++,
  );
  assert.deepEqual(asked, ["Mail Server", "Container Access"]);
  assert.equal(went, 0);
  choose!.stay();
  assert.equal(stayed, 1);
  leave(() => went++);
  choose!.proceed();
  assert.equal(went, 1);
  remove();
  assert.ok(!hasUnsaved());
});

test("removing an older guard leaves the newer one", () => {
  const first = setLeaveGuard({ dirty: () => ["A"], ask: () => {} });
  const second = setLeaveGuard({ dirty: () => ["B"], ask: () => {} });
  first();
  assert.ok(hasUnsaved());
  second();
  assert.ok(!hasUnsaved());
});
