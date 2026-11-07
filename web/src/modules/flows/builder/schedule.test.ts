import { assert, test } from "../../observe/lib/testing";
import { scheduleCron, scheduleSummary } from "./schedule";

test("Schedule node intervals are written as cron as Core writes them", () => {
  assert.equal(scheduleCron({}).cron, "0 2 * * *");
  assert.equal(
    scheduleCron({ interval: "minutes", every: 15 }).cron,
    "*/15 * * * *",
  );
  assert.equal(scheduleCron({ interval: "minutes" }).cron, "* * * * *");
  assert.equal(
    scheduleCron({ interval: "hours", every: 2, minute: 30 }).cron,
    "30 */2 * * *",
  );
  assert.equal(
    scheduleCron({ interval: "days", every: 3, time: "06:45" }).cron,
    "45 6 */3 * *",
  );
  assert.equal(
    scheduleCron({
      interval: "weeks",
      weekdays: ["fri", "mon", "wed"],
      time: "02:00",
    }).cron,
    "0 2 * * 1,3,5",
  );
  assert.equal(
    scheduleCron({ interval: "months", every: 3, dayOfMonth: 15 }).cron,
    "0 2 15 */3 *",
  );
  assert.equal(
    scheduleCron({ repeat: "cron", expression: " */5  8-18 * * 1-5 " }).cron,
    "*/5 8-18 * * 1-5",
  );
});

test("Schedule node rules that cannot be written are refused", () => {
  assert.ok(scheduleCron({ interval: "minutes", every: 60 }).error);
  assert.ok(scheduleCron({ interval: "weeks", every: 2 }).error);
  assert.ok(scheduleCron({ interval: "weeks", weekdays: [] }).error);
  assert.ok(scheduleCron({ interval: "days", time: "25:00" }).error);
  assert.ok(scheduleCron({ repeat: "cron", expression: "" }).error);
});

test("Schedule node summaries read like the canvas shows them", () => {
  assert.equal(
    scheduleSummary({ timezone: "Europe/London" }),
    "Every day at 02:00 · Europe/London",
  );
  assert.equal(
    scheduleSummary({ interval: "weeks", weekdays: ["mon", "fri"] }),
    "Mon, Fri at 02:00 · UTC",
  );
  assert.equal(
    scheduleSummary({ interval: "minutes", every: 15, timezone: "UTC" }),
    "Every 15 minutes · UTC",
  );
});
