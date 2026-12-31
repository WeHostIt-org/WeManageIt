import { assert, test } from "../observe/lib/testing";
import {
  bars,
  counts,
  jobStages,
  matches,
  person,
  progress,
  progressText,
  sections,
  today,
  took,
  usernames,
  type Job,
  type Pipeline,
  type State,
} from "./model";

const now = Date.parse("2026-12-31T18:00:00Z");
const ago = (minutes: number) => new Date(now - minutes * 60000).toISOString();
const pipe = (
  id: number,
  state: State,
  minutes: number,
  more: Partial<Pipeline> = {},
): Pipeline => ({
  project: "a:1",
  id,
  number: id,
  ref: "main",
  title: "Fix the cart",
  workflow: "",
  by: "ana",
  state,
  url: "",
  stages: [],
  createdAt: ago(minutes),
  startedAt: ago(minutes),
  finishedAt: ["running", "queued", "waiting"].includes(state)
    ? null
    : ago(minutes - 1),
  seconds: 60,
  usual: 0,
  ...more,
});

test("sections by what is happening", () => {
  const all = [
    pipe(9, "running", 2),
    pipe(8, "queued", 3, { ref: "x" }),
    pipe(7, "waiting", 4, { ref: "y" }),
    pipe(6, "failed", 5), // a newer one of main runs
    pipe(5, "failed", 6, { ref: "z" }),
    pipe(4, "passed", 7),
    pipe(3, "passed", 60 * 40),
  ];
  assert.deepEqual(
    sections(all, all, now, "UTC").map((s) => [
      s.title,
      s.items.map((p) => p.id),
    ]),
    [
      ["Running Now", [9, 8]],
      ["Needs You", [7, 5]],
      ["Finished Today", [6, 4]],
      ["Earlier", [3]],
    ],
  );
  assert.deepEqual(counts(all, now, "UTC"), {
    running: 1,
    queued: 1,
    waiting: 1,
    failed: 2,
  });
});

test("today is the day of the person's zone", () => {
  const at = "2026-12-31T04:30:00Z";
  assert.equal(today(at, now, "UTC"), true);
  assert.equal(today(at, now, "America/Toronto"), false);
  assert.equal(today(null, now, "UTC"), false);
});

test("how far a pipeline is", () => {
  const p = pipe(1, "running", 14, { usual: 22 * 60 });
  assert.equal(progress(p, now), 64);
  assert.equal(progressText(p, now), "14 min of about 22 min");
  const late = { ...p, usual: 60 };
  assert.equal(progress(late, now), 95);
  assert.equal(progressText(late, now), "14 min, longer than the usual 1 min");
  assert.equal(progress({ ...p, usual: 0 }, now), null);
  assert.equal(progressText({ ...p, startedAt: null }, now), "Starting");
});

test("durations", () => {
  assert.deepEqual([0, 40, 100, 3600, 5460].map(took), [
    "1 s",
    "40 s",
    "2 min",
    "1 h",
    "1 h 31 min",
  ]);
});

test("search", () => {
  const p = pipe(12, "passed", 9);
  assert.equal(matches(p, "team/shop", "shop CART"), true);
  assert.equal(matches(p, "team/shop", "#12 ana"), true);
  assert.equal(matches(p, "team/shop", "bo"), false);
  assert.equal(person("project_32_bot_5679ab"), "access token");
  assert.deepEqual(usernames("@ana, bo  ana"), ["ana", "bo"]);
});

test("bars, oldest first", () => {
  const got = bars(
    [pipe(2, "failed", 5, { seconds: 30 }), pipe(1, "passed", 9)],
    now,
  );
  assert.deepEqual(
    got.map((b) => [b.id, b.height]),
    [
      [1, 100],
      [2, 50],
    ],
  );
});

test("jobs under their stages", () => {
  const job = (id: number, name: string, stage: string): Job => ({
    id,
    name,
    stage,
    state: "passed",
    url: "",
    optional: false,
    startedAt: null,
    finishedAt: null,
  });
  assert.deepEqual(
    jobStages([job(1, "a", "test"), job(2, "b", "test")]).map((s) => s.name),
    ["test"],
  );
  assert.deepEqual(
    jobStages([job(1, "a", "a"), job(2, "b", "b")]).map((s) => s.name),
    [""],
  );
});
