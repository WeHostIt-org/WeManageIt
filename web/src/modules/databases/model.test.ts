import { assert, test } from "../observe/lib/testing";
import {
  connectionUse,
  formError,
  freshness,
  lastGood,
  memoryUse,
  percent,
  rate,
  remember,
  statusText,
  type Sample,
} from "./model";

const sample = (over: Partial<Sample>): Sample => ({
  at: new Date(1_800_000_000_000).toISOString(),
  ok: true,
  durationMs: 3,
  interval: 5,
  engine: "postgres",
  ...over,
});

test("a failed or old sample never reads as live", () => {
  const now = 1_800_000_000_000;
  assert.equal(
    freshness(undefined, 5, now).label,
    "Waiting For The First Sample",
  );
  assert.equal(freshness(sample({}), 5, now + 4000).label, "Live");
  assert.equal(freshness(sample({}), 5, now + 16000).label, "Stale");
  const failed = freshness(sample({ ok: false, error: "refused" }), 5, now);
  assert.equal(failed.label, "Sampling Failed");
  assert.equal(failed.tone, "bad");
  assert.equal(failed.detail, "refused");
  // The values shown come from the newest good sample.
  const list = [sample({ version: "18.1" }), sample({ ok: false })];
  assert.equal(lastGood(list)?.version, "18.1");
  assert.equal(lastGood([sample({ ok: false })]), undefined);
});

test("limits are states in words, not colours alone", () => {
  assert.equal(connectionUse(50, 100).state, undefined);
  assert.equal(connectionUse(80, 100).state, "Near Limit");
  assert.equal(connectionUse(96, 100).state, "Full");
  assert.equal(connectionUse(undefined, 100).text, "Unknown");
  assert.equal(memoryUse(10, 0).state, "No Limit");
  assert.equal(memoryUse(85, 100).state, "Filling");
  assert.equal(memoryUse(91, 100).state, "Nearly Full");
  assert.equal(statusText({ status: "found" })[0], "Found, Not Monitored");
});

test("gaps show as a dash, never as zero", () => {
  assert.equal(rate(null), "—");
  assert.equal(rate(undefined), "—");
  assert.equal(rate(0), "0.0 /s");
  assert.equal(rate(1234.4), "1,234 /s");
  assert.equal(percent(null), "—");
  assert.equal(percent(0.95), "95%");
});

test("the history keeps the newest samples", () => {
  let list: Sample[] = [];
  for (let i = 0; i < 70; i++) list = remember(list, sample({ interval: i }));
  assert.equal(list.length, 60);
  assert.equal(list[59].interval, 69);
});

test("the login form is checked before it is sent", () => {
  const f = {
    name: "Orders",
    engine: "postgres" as const,
    host: "db.internal",
    port: "5432",
    throughAgent: false,
    environmentId: "",
    username: "wmi_monitor",
    password: "x",
    background: "",
  };
  assert.equal(formError(f), "");
  assert.equal(formError({ ...f, host: "" }), "Enter the host");
  assert.equal(formError({ ...f, throughAgent: true }), "Choose the server");
  assert.equal(
    formError({ ...f, port: "70000" }),
    "Enter a port from 1 to 65535",
  );
  assert.equal(
    formError({ ...f, username: "" }),
    "Enter the user name of the monitoring login",
  );
  assert.equal(
    formError({ ...f, background: "2" }),
    "Use a background interval from 5 to 300 seconds",
  );
});
