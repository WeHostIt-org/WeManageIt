import { assert, test } from "../observe/lib/testing";
import type { AvailableTransition, Link } from "./model";
import { blockersOf, nextOf, stepsOf } from "./steps";

const columns = [
  { name: "To Do", statusIds: ["todo"] },
  { name: "In Progress", statusIds: ["doing", "waiting"] },
  { name: "Done", statusIds: ["done"] },
];
const to = (toId: string) => ({ id: "t-" + toId, toId }) as AvailableTransition;

test("the next step goes to the nearest column that a transition reaches", () => {
  const all = [to("done"), to("doing"), to("todo")];
  assert.equal(nextOf(all, columns, "todo")?.toId, "doing");
  assert.equal(nextOf(all, columns, "waiting")?.toId, "done");
  assert.equal(nextOf([to("done")], columns, "todo")?.toId, "done");
});

test("there is no next step at the end, or when only a step back is open", () => {
  assert.equal(nextOf([to("todo")], columns, "done"), null);
  assert.equal(nextOf([to("todo")], columns, "doing"), null);
});

test("without a column the next step is the only transition, never a guess", () => {
  assert.equal(stepsOf(columns, "other").at, -1);
  assert.equal(nextOf([to("doing")], [], "todo")?.toId, "doing");
  assert.equal(nextOf([to("doing"), to("done")], [], "todo"), null);
});

test("the warning names only the open issues that block it", () => {
  const link = (label: string, statusCategory: string) =>
    ({ label, issue: { statusCategory } }) as Link;
  assert.equal(
    blockersOf([
      link("is blocked by", "in_progress"),
      link("is blocked by", "done"),
      link("blocks", "todo"),
    ]).length,
    1,
  );
});
