// What the header's executions button lists and when a notice is given.
import { assert, test } from "../observe/lib/testing";
import type { Job } from "./model";
import { ExecutionTracker, later, maxNotices, soon } from "./tracker";

const job = (id: string, over: Partial<Job> = {}): Job =>
  ({
    id,
    sequence: Number(id.replace(/\D/g, "")) || 1,
    kind: "compose.deploy",
    resource: "compose:x:shop",
    label: "shop " + id,
    actor: "ada",
    state: "running",
    cancelRequested: false,
    interrupted: false,
    createdAt: "2026-01-01T00:00:00Z",
    startedAt: null,
    finishedAt: null,
    ...over,
  }) as Job;
const done = (id: string, state: Job["state"] = "succeeded") =>
  job(id, { state, finishedAt: "2026-01-01T00:01:00Z" });
const status = (code: number) =>
  Object.assign(new Error("refused"), { status: code });

// fake is a Core that holds jobs, with timers run by hand.
function fake(kept: Record<string, string> = {}) {
  const jobs = new Map<string, Job>();
  const asked: string[] = [];
  let timers: { fn: () => void; ms: number }[] = [];
  let refuse = 0;
  const tracker = new ExecutionTracker({
    read: async (path) => {
      asked.push(path);
      if (refuse) throw status(refuse);
      if (path.startsWith("/jobs?"))
        return {
          items: [...jobs.values()].filter(
            (j) =>
              j.actor === "ada" &&
              (j.state === "running" || j.state === "pending"),
          ),
          nextCursor: 0,
        };
      const found = jobs.get(path.slice("/jobs/".length));
      if (!found) throw status(404);
      return found;
    },
    setTimer: (fn, ms) => {
      const t = { fn, ms };
      timers.push(t);
      return t;
    },
    clearTimer: (t) => {
      timers = timers.filter((x) => x !== t);
    },
    load: (k) => kept[k] ?? null,
    save: (k, v) => void (kept[k] = v),
  });
  return {
    tracker,
    jobs,
    asked,
    kept,
    refuse: (code: number) => (refuse = code),
    waits: () => timers.map((t) => t.ms),
    // run fires the timers and lets the reads they start settle.
    run: async () => {
      const due = timers;
      timers = [];
      due.forEach((t) => t.fn());
      for (let i = 0; i < 20; i++) await Promise.resolve();
    },
    ids: (list: "running" | "finished" | "notices") =>
      tracker.snapshot()[list].map((j) => j.id),
  };
}
const change = (id: string) => ({ kind: "job", id });

test("it asks for the person's own executions only", async () => {
  const f = fake();
  f.jobs.set("j1", job("j1"));
  f.jobs.set("j2", job("j2", { actor: "grace" }));
  f.jobs.set("j3", job("j3", { parentId: "j1" }));
  await f.tracker.start("ada", "u1");
  assert.deepEqual(f.asked, ["/jobs?state=pending,running&actor=ada"]);
  assert.deepEqual(f.ids("running"), ["j1"]);
});

test("a list on screen reads progress, and nothing when none runs", async () => {
  const f = fake();
  await f.tracker.start("ada", "u1");
  f.tracker.refresh();
  assert.deepEqual(f.waits(), []);
  f.jobs.set("j1", job("j1"));
  await f.tracker.read();
  f.jobs.set("j1", job("j1", { progress: { percent: 40, events: 1 } }));
  f.tracker.refresh();
  await f.run();
  assert.equal(f.tracker.snapshot().running[0].progress?.percent, 40);
});

test("a closed window's execution gives a notice when it ends", async () => {
  const f = fake();
  await f.tracker.start("ada", "u1");
  f.jobs.set("j1", job("j1"));
  f.tracker.started("j1");
  const closed = f.tracker.opened("j1");
  await f.run();
  assert.deepEqual(f.ids("running"), ["j1"]);
  closed();
  f.jobs.set("j1", done("j1", "failed"));
  f.tracker.changed([change("j1")]);
  assert.deepEqual(f.waits(), [soon]);
  await f.run();
  assert.deepEqual(f.ids("running"), []);
  assert.deepEqual(f.ids("finished"), ["j1"]);
  assert.deepEqual(f.ids("notices"), ["j1"]);
  // Opening it is reading the notice.
  f.tracker.opened("j1")();
  assert.deepEqual(f.ids("notices"), []);
  assert.deepEqual(f.ids("finished"), ["j1"]);
});

test("an open window, or one that showed the end, gives none", async () => {
  const f = fake();
  await f.tracker.start("ada", "u1");
  f.jobs.set("j1", job("j1"));
  f.jobs.set("j2", job("j2"));
  f.tracker.started("j1");
  f.tracker.started("j2");
  await f.run();
  f.tracker.opened("j1");
  const second = f.tracker.opened("j2");
  f.jobs.set("j1", done("j1"));
  f.jobs.set("j2", done("j2"));
  f.tracker.saw(done("j2"));
  second();
  f.tracker.changed([change("j1"), change("j2")]);
  await f.run();
  assert.deepEqual(f.ids("notices"), []);
  assert.deepEqual(f.ids("finished").sort(), ["j1", "j2"]);
});

test("a schedule's run is listed but does not interrupt", async () => {
  const f = fake();
  f.jobs.set("j1", job("j1"));
  await f.tracker.start("ada", "u1");
  f.jobs.set("j1", done("j1"));
  f.tracker.changed(null);
  await f.run();
  assert.deepEqual(f.ids("finished"), ["j1"]);
  assert.deepEqual(f.ids("notices"), []);
});

test("other people's executions cost one read, then none", async () => {
  const f = fake();
  await f.tracker.start("ada", "u1");
  f.jobs.set("j9", job("j9", { actor: "grace" }));
  f.tracker.changed([change("j9")]);
  f.tracker.changed([change("j9"), { kind: "api", id: "/stacks" }]);
  assert.deepEqual(f.waits(), [later]);
  await f.run();
  // Never by its id: whose it is stays with Core.
  assert.ok(!f.asked.includes("/jobs/j9"));
  f.tracker.changed([change("j9")]);
  assert.deepEqual(f.waits(), []);
});

test("refused, it stops and shows nothing", async () => {
  const f = fake();
  f.refuse(403);
  await f.tracker.start("ada", "u1");
  assert.equal(f.tracker.snapshot().on, false);
  f.tracker.changed([change("j1")]);
  f.tracker.started("j1");
  f.tracker.saw(job("j1"));
  assert.deepEqual(f.waits(), []);
});

test("an execution they may no longer see is dropped quietly", async () => {
  const f = fake();
  f.jobs.set("j1", job("j1"));
  await f.tracker.start("ada", "u1");
  f.tracker.started("j1");
  f.jobs.delete("j1");
  await f.run();
  assert.deepEqual(f.ids("running"), []);
  assert.deepEqual(f.ids("finished"), []);
  assert.deepEqual(f.ids("notices"), []);
});

test("a failed read keeps the list and tries again", async () => {
  const f = fake();
  f.jobs.set("j1", job("j1"));
  await f.tracker.start("ada", "u1");
  f.refuse(502);
  f.tracker.changed([change("j1")]);
  await f.run();
  assert.deepEqual(f.ids("running"), ["j1"]);
  assert.equal(f.waits().length, 1);
});

test("a reload keeps what was followed, as ids only", async () => {
  const kept = {};
  const f = fake(kept);
  f.jobs.set("j1", job("j1"));
  f.jobs.set("j2", job("j2"));
  await f.tracker.start("ada", "u1");
  f.tracker.started("j1");
  f.tracker.started("j2");
  await f.run();
  f.jobs.set("j2", done("j2"));
  f.tracker.changed([change("j2")]);
  await f.run();
  const text = Object.values(kept).join();
  assert.doesNotMatch(text, /shop/);

  const again = fake(kept);
  again.jobs.set("j1", done("j1"));
  again.jobs.set("j2", done("j2"));
  await again.tracker.start("ada", "u1");
  assert.deepEqual(again.ids("notices"), ["j1"]);
  assert.deepEqual(again.ids("finished").sort(), ["j1", "j2"]);

  // Someone else signing in in the same tab gets none of it.
  const other = fake(kept);
  other.jobs.set("j1", done("j1"));
  await other.tracker.start("grace", "u2");
  assert.deepEqual(other.ids("finished"), []);
});

test("many ending at once show a few notices", async () => {
  const f = fake();
  await f.tracker.start("ada", "u1");
  for (let i = 1; i <= 6; i++) {
    f.jobs.set("j" + i, done("j" + i));
    f.tracker.started("j" + i);
  }
  await f.run();
  assert.equal(f.ids("notices").length, maxNotices);
  assert.equal(f.ids("finished").length, 6);
  f.tracker.clear();
  assert.equal(f.ids("notices").length + f.ids("finished").length, 0);
});
