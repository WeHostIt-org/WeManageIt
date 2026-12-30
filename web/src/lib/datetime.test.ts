import { assert, test } from "../modules/observe/lib/testing";
import {
  autoPrefs,
  dateTimePrefs,
  firstDayOfWeek,
  formatDate,
  formatDateTime,
  formatFields,
  formatRelative,
  formatRelativeShort,
  formatTime,
  inWeekOrder,
  mergePrefs,
  parsePrefs,
  setDateTimePrefs,
  wallTime,
  weekStartBefore,
  type DateTimePrefs,
} from "./datetime";

declare const require: (id: string) => any;

const at = "2026-12-08T14:05:09Z";
const utc = (p: Partial<DateTimePrefs>): DateTimePrefs => ({
  ...autoPrefs,
  timeZone: "UTC",
  ...p,
});
const fields = {
  year: "numeric",
  month: "numeric",
  day: "numeric",
  hour: "numeric",
  minute: "2-digit",
} as const;

test("each date format lays out the date", () => {
  assert.equal(
    formatDate(at, undefined, utc({ dateFormat: "ymd" })),
    "2026-12-08",
  );
  assert.equal(
    formatDate(at, undefined, utc({ dateFormat: "dmy" })),
    "08/12/2026",
  );
  assert.equal(
    formatDate(at, undefined, utc({ dateFormat: "mdy" })),
    "12/08/2026",
  );
  assert.match(
    formatDate(at, undefined, utc({ dateFormat: "dmony" })),
    /^8 \S+ 2026$/,
  );
  // Without a year, the layout keeps its order.
  assert.equal(
    formatDate(
      at,
      { month: "short", day: "numeric" },
      utc({ dateFormat: "dmy" }),
    ),
    "08/12",
  );
  // Automatic is the browser's own layout.
  assert.equal(
    formatDate(at, undefined, utc({})),
    new Date(at).toLocaleDateString(undefined, { timeZone: "UTC" }),
  );
});

test("the clock is 12 or 24 hours", () => {
  const p24 = utc({ dateFormat: "ymd", clock: "24" });
  assert.equal(formatDateTime(at, fields, p24), "2026-12-08 14:05");
  const p12 = utc({ dateFormat: "ymd", clock: "12" });
  assert.match(
    formatDateTime(at, fields, p12),
    /^2026-12-08 2:05\s?(PM|pm|p\.m\.)$/,
  );
  assert.match(formatTime(at, undefined, utc({ clock: "24" })), /^14:05:09$/);
  // A caller's own hourCycle gives way to the person's choice.
  assert.match(
    formatTime(
      at,
      { hour: "2-digit", minute: "2-digit", hourCycle: "h23" },
      p12,
    ),
    /^0?2:05\s?(PM|pm|p\.m\.)$/,
  );
});

test("times convert to the chosen zone across a daylight-saving change", () => {
  const berlin: DateTimePrefs = {
    timeZone: "Europe/Berlin",
    dateFormat: "ymd",
    clock: "24",
    weekStart: "auto",
  };
  // Clocks went forward at 01:00 UTC on 29 March 2026.
  assert.equal(
    formatDateTime("2026-03-29T00:30:00Z", fields, berlin),
    "2026-03-29 01:30",
  );
  assert.equal(
    formatDateTime("2026-03-29T01:30:00Z", fields, berlin),
    "2026-03-29 03:30",
  );
  // And back at 01:00 UTC on 25 October 2026.
  assert.equal(
    formatDateTime("2026-10-25T00:30:00Z", fields, berlin),
    "2026-10-25 02:30",
  );
  assert.equal(
    formatDateTime("2026-10-25T01:30:00Z", fields, berlin),
    "2026-10-25 02:30",
  );
  // The date itself follows the zone.
  assert.equal(
    formatDate("2026-12-08T03:00:00Z", undefined, {
      ...berlin,
      timeZone: "America/New_York",
    }),
    "2026-12-07",
  );
  // A caller's own zone (a chart in UTC) wins over the preference.
  assert.equal(
    formatDateTime(at, { ...fields, timeZone: "UTC" }, berlin),
    "2026-12-08 14:05",
  );
});

test("Intl-style calls give exactly their fields", () => {
  const p = utc({ dateFormat: "ymd", clock: "24" });
  assert.equal(
    formatFields(at, { hour: "2-digit", minute: "2-digit" }, p),
    "14:05",
  );
  assert.equal(formatFields(at, undefined, p), "2026-12-08");
  assert.match(
    formatFields(at, { dateStyle: "medium", timeStyle: "short" }, p),
    /^2026-12-08 14:05$/,
  );
});

test("the first day of the week", () => {
  assert.equal(firstDayOfWeek({ ...autoPrefs, weekStart: "monday" }), 1);
  assert.equal(firstDayOfWeek({ ...autoPrefs, weekStart: "sunday" }), 0);
  assert.equal(firstDayOfWeek({ ...autoPrefs, weekStart: "saturday" }), 6);
  assert.equal(firstDayOfWeek(autoPrefs, "en-US"), 0);
  assert.equal(firstDayOfWeek(autoPrefs, "en-GB"), 1);
  const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
  assert.deepEqual(
    inWeekOrder(days, 0, { ...autoPrefs, weekStart: "saturday" }).map(
      ([d]) => d,
    ),
    ["Sat", "Sun", "Mon", "Tue", "Wed", "Thu", "Fri"],
  );
  // A Monday-first list keeps its own indexes.
  assert.deepEqual(
    inWeekOrder(["mon", "tue", "wed", "thu", "fri", "sat", "sun"], 1, {
      ...autoPrefs,
      weekStart: "sunday",
    })[0],
    ["sun", 6],
  );
  // Wednesday 11 November 2026.
  const wed = new Date(2026, 10, 11, 15);
  assert.deepEqual(
    weekStartBefore(wed, { ...autoPrefs, weekStart: "monday" }),
    new Date(2026, 10, 9),
  );
  assert.deepEqual(
    weekStartBefore(wed, { ...autoPrefs, weekStart: "sunday" }),
    new Date(2026, 10, 8),
  );
});

test("a person's choice wins over the instance default, field by field", () => {
  const instance = parsePrefs({
    timeZone: "Europe/Berlin",
    dateFormat: "dmy",
    clock: "24",
  });
  const own = parsePrefs({ dateFormat: "ymd", timeZone: "Not/AZone" });
  assert.equal(own.timeZone, "auto");
  assert.deepEqual(mergePrefs(own, instance), {
    timeZone: "Europe/Berlin",
    dateFormat: "ymd",
    clock: "24",
    weekStart: "auto",
  });
  setDateTimePrefs({ own, instance });
  assert.equal(dateTimePrefs().dateFormat, "ymd");
  assert.equal(formatDate("2026-12-08T12:00:00Z"), "2026-12-08");
  setDateTimePrefs({ own: autoPrefs, instance: autoPrefs });
});

test("relative times and empty values", () => {
  const now = Date.parse(at);
  assert.equal(formatRelative(now - 45 * 864e5, now), "45 days ago");
  assert.equal(formatRelative(now + 3 * 3600e3, now), "in 3 hours");
  assert.equal(formatRelativeShort(now, now), "now");
  assert.equal(formatRelativeShort(now - 30e3, now), "30s");
  assert.equal(formatRelativeShort(now - 12 * 60e3, now), "12m");
  assert.equal(formatRelativeShort(now - 3 * 3600e3, now), "3h");
  assert.equal(formatRelativeShort(now - 45 * 864e5, now), "45d");
  assert.equal(formatRelativeShort(now + 5 * 60e3, now), "in 5m");
  assert.equal(formatRelativeShort(null, now), "");
  assert.equal(formatDateTime(null), "");
  assert.equal(formatDate("not a date"), "");
});

// Every date the app shows goes through lib/datetime.ts: new code that
// formats one itself fails here.
test("no page formats dates outside lib/datetime.ts", () => {
  const fs = require("node:fs"),
    path = require("node:path"),
    cwd: string = require("node:process").cwd();
  const src = [path.join(cwd, "src"), path.join(cwd, "web", "src")].find(
    (d: string) => fs.existsSync(path.join(d, "lib", "datetime.ts")),
  );
  assert.ok(src, "web/src");
  // Parsing helpers that read a moment's parts in a zone (never shown).
  const allowed = new Set([
    "lib/datetime.ts",
    "modules/dashboard/time.ts",
    "modules/observe/lib/units.ts",
    "modules/observe/lib/transformations.ts",
    "modules/flows/builder/ScheduleSettings.tsx",
  ]);
  const banned =
    /\.toLocale(Date|Time)String\(|new Intl\.DateTimeFormat\(|Intl\.DateTimeFormat\(\)|new Date\([^()]*\)\.toLocaleString\(/;
  const found: string[] = [];
  const walk = (dir: string) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, e.name);
      if (e.isDirectory()) walk(p);
      else if (/\.tsx?$/.test(e.name) && !/\.test\.tsx?$/.test(e.name)) {
        const rel = path.relative(src, p).split(path.sep).join("/");
        if (allowed.has(rel)) continue;
        fs.readFileSync(p, "utf8")
          .split("\n")
          .forEach((line: string, i: number) => {
            if (banned.test(line))
              found.push(`${rel}:${i + 1}: ${line.trim()}`);
          });
      }
    }
  };
  walk(src);
  assert.deepEqual(found, [], "use formatDateTime, formatDate or formatTime");
});

test("a datetime-local value is read on the clocks of a time zone", () => {
  const read = (v: string, zone: string) =>
    new Date(wallTime(v, zone)).toISOString();
  assert.equal(read("2026-12-08T14:05", "UTC"), "2026-12-08T14:05:00.000Z");
  assert.equal(
    read("2026-12-08T14:05:09", "America/Toronto"),
    "2026-12-08T19:05:09.000Z",
  );
  assert.equal(
    read("2026-07-08T00:30", "Asia/Kolkata"),
    "2026-07-07T19:00:00.000Z",
  );
  // The day the clocks change, before and after they do.
  assert.equal(
    read("2026-03-08T01:30", "America/Toronto"),
    "2026-03-08T06:30:00.000Z",
  );
  assert.equal(
    read("2026-03-08T03:30", "America/Toronto"),
    "2026-03-08T07:30:00.000Z",
  );
  assert.equal(
    read("2026-03-08T02:30", "America/Toronto"),
    "2026-03-08T07:30:00.000Z",
  );
  assert.ok(Number.isNaN(wallTime("", "UTC")));
});
