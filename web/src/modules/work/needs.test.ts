import { assert, test } from "../observe/lib/testing";
import type { InboxItem } from "../notify/myModel";
import type { IssueRow } from "./model";
import { needsOf, needsTitle, type Asked } from "./needs";

const issue = (key: string, more: Partial<IssueRow> = {}) =>
  ({ id: key, key, dueDate: null, ...more }) as IssueRow;
const notice = (id: number, title: string, link: string, readAt = "") =>
  ({ id, title, link, readAt: readAt || null }) as InboxItem;

test("Home lists what waits for the person, what others wait for first", () => {
  const list = needsOf(
    [
      { id: "1", canRespond: true } as Asked,
      { id: "2", canRespond: false } as Asked,
    ],
    [
      notice(1, "Mentioned in OPS-4", "#work/OPS-4"),
      notice(2, "Mentioned in OPS-5", "#work/OPS-5", "2026-12-01"),
      notice(3, "Assigned: OPS-6", "#work/OPS-6"),
      notice(4, "Mentioned In a page", "#docs/1"),
    ],
    [
      issue("OPS-7", { dueDate: "2026-12-20" }),
      issue("OPS-8", { dueDate: "2026-12-10", flagged: true }),
      issue("OPS-9", { dueDate: "2026-12-26" }),
      issue("OPS-10", { flagged: true }),
    ],
    "2026-12-26",
  );
  assert.deepEqual(
    list.map((n) => n.id),
    ["a1", "m1", "lOPS-8", "lOPS-7", "sOPS-10"],
  );
});

test("Home's heading counts them in words", () => {
  assert.equal(needsTitle(0), "Nothing Needs You");
  assert.equal(needsTitle(1), "1 Thing Needs You");
  assert.equal(needsTitle(3), "3 Things Need You");
});
