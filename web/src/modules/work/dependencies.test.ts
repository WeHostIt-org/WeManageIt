import { assert, test } from "../observe/lib/testing";
import { dependencyLines } from "./dependencies";
import type { TimelineItem } from "./model";

const item = (id: string, startDate: string, dueDate: string, by: string[]) =>
  ({ id, startDate, dueDate, blockedBy: by }) as TimelineItem;

test("lines join blocking and blocked bars", () => {
  const items = [
    item("a", "2027-03-01", "2027-03-02", []),
    item("b", "2027-03-05", "2027-03-06", ["a", "gone"]),
    item("c", "2027-03-02", "2027-03-03", ["a"]),
    item("d", "", "", ["a"]),
    item("e", "2027-06-01", "2027-06-02", ["a"]),
  ];
  const lines = dependencyLines(items, "2027-03-01", "2027-03-31", 10, 40);
  assert(lines.length === 2);
  assert(lines[0].id === "a>b" && !lines[0].late);
  assert(lines[0].path === "M20 20H32V60H40");
  assert(lines[1].id === "a>c" && lines[1].late);
  assert(lines[1].path === "M20 20H28V40H2V100H10");
});
