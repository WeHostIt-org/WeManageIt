import { assert, test } from "../observe/lib/testing";
import {
  amount,
  basisText,
  breakdownTitle,
  changeText,
  formatMoney,
  forbidden,
  isAmount,
  isMonth,
  levelTone,
  partsOf,
  ratesNote,
  shiftMonth,
  sourceState,
  trendBars,
  unattachedRef,
  type CostSource,
  type TrendMonth,
} from "./model";

const eur = (a: string) => ({ amount: a, currency: "EUR" });

test("amount reads decimal strings and treats junk as zero", () => {
  assert.equal(amount(eur("12.345678")), 12.345678);
  assert.equal(amount("0"), 0);
  assert.equal(amount(eur("x")), 0);
  assert.equal(amount(null), 0);
});

test("formatMoney shows two decimals in the amount's currency", () => {
  assert.equal(formatMoney(eur("1234.5"), "en-GB"), "€1,234.50");
  assert.equal(formatMoney({ amount: "3", currency: "USD" }, "en-US"), "$3.00");
  assert.equal(formatMoney(null), "Unknown");
});

test("changeText describes the change, and new costs", () => {
  assert.equal(changeText(0.124), "+12%");
  assert.equal(changeText(-0.5), "−50%");
  assert.equal(changeText(0.001), "No change");
  assert.equal(changeText(null, eur("0")), "New");
  assert.equal(changeText(null, eur("5")), "—");
});

test("levelTone maps budget levels", () => {
  assert.equal(levelTone("exceeded"), "bad");
  assert.equal(levelTone("warning"), "warn");
  assert.equal(levelTone("ok"), "good");
  assert.equal(levelTone("?"), "unknown");
});

test("sourceState tells failing, removed and unread sources apart", () => {
  const s: CostSource = {
    id: "x",
    kind: "plugin",
    label: "OVHcloud",
    state: "active",
    lastRun: null,
    lastOk: null,
    error: "",
    invalid: 0,
    lines: 0,
    provider: "ovhcloud",
  };
  assert.equal(sourceState(s)[1], "Not read yet");
  assert.equal(
    sourceState({ ...s, lastOk: "2026-11-01T00:00:00Z" })[1],
    "Reading",
  );
  assert.equal(sourceState({ ...s, error: "timeout" })[0], "bad");
  assert.equal(
    sourceState({ ...s, state: "removed", error: "x" })[1],
    "Removed",
  );
});

test("trendBars adds the forecast to the current month only", () => {
  const months: TrendMonth[] = [
    { month: "2026-10", spend: eur("100"), forecast: eur("100"), parts: {} },
    { month: "2026-11", spend: eur("20"), forecast: eur("110"), parts: {} },
  ];
  const { categories, series } = trendBars(months);
  assert.equal(categories.length, 2);
  assert.deepEqual(series[0].values, [100, 20]);
  assert.deepEqual(series[1].values, [null, 110]);
  assert.equal(trendBars(months.slice(0, 1)).series.length, 1);
});

test("partsOf keeps the largest parts over all months", () => {
  const months: TrendMonth[] = [
    {
      month: "2026-10",
      spend: eur("0"),
      forecast: eur("0"),
      parts: { a: eur("1"), b: eur("5") },
    },
    {
      month: "2026-11",
      spend: eur("0"),
      forecast: eur("0"),
      parts: { a: eur("10"), c: eur("2") },
    },
  ];
  assert.deepEqual(partsOf(months, 2), ["a", "b"]);
});

test("shiftMonth crosses years", () => {
  assert.equal(shiftMonth("2026-01", -1), "2025-12");
  assert.equal(shiftMonth("2026-12", 1), "2027-01");
  assert.equal(shiftMonth("2026-11", -12), "2025-11");
});

test("ratesNote formats the ISO date and keeps other notes", () => {
  const note = ratesNote("ECB rates of 2026-12-07");
  assert.ok(!note.includes("2026-12-07"));
  assert.ok(note.startsWith("ECB rates of "));
  assert.equal(ratesNote("No ECB rates yet"), "No ECB rates yet");
});

test("breakdownTitle names the Unattached tab's rows", () => {
  assert.equal(breakdownTitle("server", "Server"), "Costs by Server");
  assert.equal(breakdownTitle("unattached", "Cost"), "Unattached Costs");
});

test("unattachedRef finds the resource of an unattached row", () => {
  assert.equal(
    unattachedRef("plugin:ovh:main|ovhcloud:dedicated/ns1.example|ns1"),
    "ovhcloud:dedicated/ns1.example",
  );
  assert.equal(unattachedRef("manual|manual/abc|Licence"), "");
  assert.equal(unattachedRef("plugin:aws:main||Support"), "");
});

test("isAmount and isMonth validate input", () => {
  assert.ok(isAmount("12.50"));
  assert.ok(isAmount("0"));
  assert.ok(!isAmount("0", true));
  assert.ok(!isAmount("-1"));
  assert.ok(!isAmount("1.1234567"));
  assert.ok(!isAmount("1e5"));
  assert.ok(isMonth("2026-11"));
  assert.ok(!isMonth("2026-13"));
  assert.ok(!isMonth("2026-1"));
});

test("basisText explains estimated days", () => {
  assert.equal(basisText("even", 0, 30), "Split evenly.");
  assert.ok(basisText("cpu", 30, 30).includes("no usage was recorded"));
  assert.ok(basisText("cpu-memory", 3, 30).includes("3 of 30 days"));
  assert.ok(basisText("memory", 0, 30).endsWith("from Observe metrics."));
});

test("forbidden recognises permission errors", () => {
  assert.ok(forbidden("You do not have permission for this operation"));
  assert.ok(forbidden("This needs the Manage Costs right"));
  assert.ok(!forbidden("Could not read costs"));
});
