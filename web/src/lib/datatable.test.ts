import { assert, test } from "../modules/observe/lib/testing";
import {
  csvName,
  csvOf,
  heightKey,
  maxHeight,
  minHeight,
  pickRows,
  tableHeight,
  usualHeight,
  type DataColumn,
} from "./datatable";

const start = Date.UTC(2026, 11, 28, 3, 0),
  minute = 60_000;
const values = [210, null, 1204, 96];
const states = ["Up", "Down", "Slow", "Up"];
const columns: DataColumn[] = [
  {
    label: "Time",
    time: true,
    value: (r) => start + r * minute,
    text: (r) => `03:0${r}`,
  },
  {
    label: "Response (ms)",
    value: (r) => values[r],
    text: (r) =>
      values[r] === null ? "No sample" : values[r]!.toLocaleString("en"),
  },
  { label: "State", value: (r) => states[r], text: (r) => states[r] },
];

test("search finds rows by what their cells read as, every word", () => {
  const find = (query: string) => pickRows(columns, 4, { query });
  assert.deepEqual(find(""), [0, 1, 2, 3]);
  assert.deepEqual(find("no sample"), [1]);
  assert.deepEqual(find("1,204"), [2]);
  assert.deepEqual(find("UP 03:03"), [3]);
  assert.deepEqual(find("nothing"), []);
});

test("the date range keeps both of its ends", () => {
  assert.deepEqual(
    pickRows(columns, 4, {
      query: "",
      from: start + minute,
      to: start + 2 * minute,
    }),
    [1, 2],
  );
});

test("rows sort by number, and missing values stay last", () => {
  const by = (column: number, desc: boolean) =>
    pickRows(columns, 4, { query: "", sort: { column, desc } });
  assert.deepEqual(by(1, false), [3, 0, 2, 1]);
  assert.deepEqual(by(1, true), [2, 0, 3, 1]);
  assert.deepEqual(by(0, true), [3, 2, 1, 0]);
  assert.deepEqual(by(2, false), [1, 2, 0, 3]);
});

test("CSV holds the rows shown, in order, with raw values", () => {
  assert.equal(
    csvOf(columns, [2, 1]),
    "Time,Response (ms),State\r\n" +
      "2026-12-28T03:02:00.000Z,1204,Slow\r\n" +
      "2026-12-28T03:01:00.000Z,,Down",
  );
  const odd = ['a "b", c', "=1+1", "-x"];
  const one: DataColumn[] = [
    { label: "Name", value: (r) => odd[r], text: (r) => odd[r] },
  ];
  assert.equal(csvOf(one, [0, 1, 2]), `Name\r\n"a ""b"", c"\r\n'=1+1\r\n'-x`);
  assert.equal(
    csvName("Checkout API: response/time"),
    "checkout-api-response-time.csv",
  );
  assert.equal(csvName("…"), "chart.csv");
});

test("the height stays in bounds and follows the arrow keys", () => {
  assert.equal(tableHeight(NaN), usualHeight);
  assert.equal(tableHeight(10), minHeight);
  assert.equal(tableHeight(9999), maxHeight);
  assert.equal(heightKey("ArrowDown", false, 320), 360);
  assert.equal(heightKey("ArrowUp", true, 320), 160);
  assert.equal(heightKey("a", false, 320), null);
});
