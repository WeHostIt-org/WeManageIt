import { assert, test } from "../observe/lib/testing";
import {
  choicesOf,
  filtersIn,
  lostChoices,
  queryOf,
  sent,
  switched,
  taxNumberText,
  valueText,
  type OwnField,
} from "./ownfields";
import { daysOf, metricText, periodText } from "./reporting";

const before = [
  { id: "a", name: "Health" },
  { id: "b", name: "Retail" },
];
const f = (id: string, kind: OwnField["kind"]) =>
  ({ id, kind, choices: before }) as OwnField;

test("choices keep their IDs", () => {
  // Another order, another case, one more.
  assert.deepEqual(choicesOf("Retail\n\n health \nSchools", before), [
    { id: "b", name: "Retail" },
    { id: "a", name: "health" },
    { id: "", name: "Schools" },
  ]);
  // A line written anew renames.
  assert.deepEqual(choicesOf("Healthcare\nRetail", before)[0], {
    id: "a",
    name: "Healthcare",
  });
  assert.deepEqual(lostChoices(before, choicesOf("Retail", before)), [
    before[0],
  ]);
});

test("values read as words", () => {
  assert.equal(valueText(f("1", "many"), "b,a"), "Health, Retail");
  assert.equal(valueText(f("1", "yesno"), undefined), "No");
  assert.equal(valueText(f("1", "text"), undefined), "");
  assert.equal(valueText(f("1", "person"), "x", []), "Someone who left");
});

test("a form sends the fields it knows, or none", () => {
  assert.equal(sent(undefined, { a: "1" }), undefined);
  assert.deepEqual(sent([f("a", "text"), f("b", "text")], { a: "1", c: "2" }), {
    a: "1",
  });
});

test("a list replaces the filters of the one before", () => {
  const at: Record<string, string> = {
    "field.a": "1",
    kind: "customer",
    company: "c1",
    list: "x",
  };
  assert.deepEqual(filtersIn(at), { "field.a": "1", kind: "customer" });
  assert.equal(
    queryOf({ sort: "name", q: "", kind: "a b" }),
    "kind=a+b&sort=name",
  );
  assert.deepEqual(switched(at, "kind=partner", "y"), {
    "field.a": "",
    kind: "partner",
    list: "y",
  });
});

test("tax numbers have their letters", () => {
  assert.equal(taxNumberText("ca-gst", "123456782RT0001"), "123456782 RT0001");
  assert.equal(taxNumberText("eu-de", "136695976"), "DE 136695976");
});

test("reports say their numbers in words", () => {
  const m = (metric: string, value: string, of = "") => ({ metric, value, of });
  assert.deepEqual(metricText(m("agreed", "1", "1"), "CAD"), [
    "Agreed",
    "1 of 1 deal",
  ]);
  assert.deepEqual(metricText(m("reply", ""), "CAD"), [
    "First Reply in Time",
    "—",
  ]);
  assert.deepEqual(metricText(m("stay", "1"), "CAD"), [
    "Average Stay",
    "1 year",
  ]);
  assert.deepEqual(daysOf("quarter", new Date(2026, 10, 9)), {
    since: "2026-10-01",
    until: "2026-11-09",
  });
  assert.deepEqual(daysOf("", new Date()), {});
  assert.match(
    periodText({ since: "2026-06-01", until: "2026-06-30" }, "month", true),
    /June 2026/,
  );
});
