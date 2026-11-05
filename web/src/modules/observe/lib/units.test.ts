import { assert, test } from "./testing";
import {
  formatValue,
  toFixed,
  getValueFormat,
  formattedValueToString,
} from "./units";

const f = (v: number, unit: string, d?: number) =>
  formatValue(v, unit, d, "utc");

test("Grafana-documented outputs", () => {
  assert.equal(f(1536, "bytes"), "1.50 KiB");
  assert.equal(f(3700, "s"), "1.03 hour");
  assert.equal(f(0.256, "percentunit"), "25.6%");
  assert.equal(f(50, "percent"), "50%");
  assert.equal(f(1500, "decbytes"), "1.50 kB");
  assert.equal(f(1500, "short"), "1.50 K");
  assert.equal(f(2000000, "short"), "2 Mil");
  assert.equal(f(1500, "ms"), "1.50 s");
  assert.equal(f(1500000, "bps"), "1.50 Mb/s");
  assert.equal(f(2048, "binBps"), "2 KiB/s");
  assert.equal(f(1, "KBs"), "1 kB/s");
  assert.equal(f(12, "reqps"), "12 req/s");
  assert.equal(f(1500, "ops"), "1.50K ops/s");
  assert.equal(f(1234, "currencyUSD"), "$1.23K");
  assert.equal(f(-5, "currencyEUR"), "-€5");
  assert.equal(f(21.5, "celsius"), "21.5 °C");
  assert.equal(f(1500, "ns"), "1.50 µs");
  assert.equal(f(0.5, "s"), "500 ms");
  assert.equal(f(90, "m"), "1.50 hour");
  assert.equal(f(36, "h"), "1.50 day");
  assert.equal(f(1200, "hertz"), "1.20 kHz");
  assert.equal(f(1500, "lengthm"), "1.50 km");
  assert.equal(f(2, "massKg"), "2 kg");
  assert.equal(f(1500, "watt"), "1.50 kW");
  assert.equal(f(3, "kwatt"), "3 kW");
  assert.equal(f(1, "bool"), "True");
  assert.equal(f(0, "bool_yes_no"), "No");
  assert.equal(f(1, "bool_on_off"), "On");
  assert.equal(f(3.14159, "none", 2), "3.14");
  assert.equal(f(0, "dateTimeAsIso"), "1970-01-01 00:00:00");
  assert.equal(f(1024 * 1024 * 3, "bytes"), "3 MiB");
  assert.equal(f(0, "bytes"), "0 B");
});

test("durations", () => {
  assert.equal(f(3700, "dtdurations"), "1 hour");
  assert.equal(f(3700, "dtdurations", 1), "1 hour, 1 minute");
  assert.equal(f(1500, "dtdurationms"), "1 second");
  assert.equal(f(0, "dtdurations"), "0 seconds");
});

test("toFixed decimals", () => {
  assert.equal(toFixed(0.000123), "0.000123");
  assert.equal(toFixed(1.5), "1.50");
  assert.equal(toFixed(100), "100");
  assert.equal(toFixed(2.5, 3), "2.500");
  assert.equal(toFixed(12345.678), "12346");
});

test("custom units", () => {
  assert.equal(f(5, "suffix:apples"), "5 apples");
  assert.equal(f(5, "prefix:#"), "#5");
  assert.equal(f(5, "widgets"), "5 widgets");
  assert.equal(
    formattedValueToString(getValueFormat("count:jobs")(2000)),
    "2K jobs",
  );
  assert.equal(f(Number.NaN, "bytes"), "NaN");
});
