import { assert, test } from "../modules/observe/lib/testing";
import type { Health } from "./api";
import {
  HealthMonitor,
  healthOptions,
  retryDelay,
  TRANSFER_MS,
  type EnvironmentHealth,
  type HealthAnswer,
} from "./healthpoll";

const facts = (running: number): Health => ({
  name: "host",
  version: "28",
  os: "Linux",
  cpus: 4,
  memory: 1,
  containers: 9,
  running,
});

const options = { timeoutMs: 5000, retryMs: 30_000, retryMaxMs: 120_000 };

type Read = {
  id: string;
  fresh: boolean;
  waitMs: number;
  signal: AbortSignal;
  answer: (a: HealthAnswer, at?: number) => Promise<void>;
  fail: (e: Error) => Promise<void>;
};

// A fake clock and a Core that answers when the test says so.
function setup() {
  let now = 1_000_000,
    seq = 0,
    shown: Record<string, EnvironmentHealth> = {};
  const timers = new Map<number, { at: number; fn: () => void }>();
  const reads: Read[] = [];
  const settle = () => new Promise<void>((r) => setTimeout(r, 0));
  const monitor = new HealthMonitor(
    {
      read: (id, fresh, waitMs, signal) =>
        new Promise((resolve, reject) => {
          reads.push({
            id,
            fresh,
            waitMs,
            signal,
            answer: (answer, at = now) => {
              resolve({ answer, at });
              return settle();
            },
            fail: (e) => {
              reject(e);
              return settle();
            },
          });
        }),
      now: () => now,
      setTimer: (fn, ms) => {
        timers.set(++seq, { at: now + ms, fn });
        return seq;
      },
      clearTimer: (t) => timers.delete(t as number),
      onChange: (all) => (shown = all),
    },
    options,
  );
  return {
    monitor,
    reads,
    timers,
    now: () => now,
    shown: () => shown,
    /** Takes the reads started since the last call. */
    started: () => reads.splice(0),
    advance(ms: number) {
      const end = now + ms;
      for (;;) {
        const next = [...timers.entries()]
          .filter(([, t]) => t.at <= end)
          .sort((a, b) => a[1].at - b[1].at)[0];
        if (!next) break;
        timers.delete(next[0]);
        now = next[1].at;
        next[1].fn();
      }
      now = end;
    },
  };
}

test("each environment shows as it answers, whatever the others do", async () => {
  const f = setup();
  f.monitor.check(["slow", "quick"], true);
  const [slow, quick] = f.started();
  assert.equal(slow.id, "slow");
  await quick.answer(facts(3));
  assert.equal(f.shown().quick.health?.running, 3);
  assert.equal(f.shown().quick.checkedAt, f.now());
  assert.deepEqual(f.shown().slow, {});
  // The next check reads the one that answered, not the one in flight.
  f.monitor.check(["slow", "quick"]);
  assert.deepEqual(
    f.started().map((r) => [r.id, r.fresh]),
    [["quick", false]],
  );
});

test("a read that hangs is given up and does not stop later ones", async () => {
  const f = setup();
  f.monitor.check(["a"]);
  const [hung] = f.started();
  assert.equal(hung.waitMs, 5000);
  f.advance(options.timeoutMs + TRANSFER_MS - 1);
  assert.equal(f.shown().a, undefined);
  f.advance(1);
  assert.match(f.shown().a.failure ?? "", /timeout/);
  assert.ok(hung.signal.aborted);
  // Its late answer changes nothing.
  await hung.answer(facts(1));
  assert.equal(f.shown().a.health, undefined);
  f.advance(options.retryMs);
  f.monitor.check(["a"]);
  assert.equal(f.started().length, 1);
});

test("an unreachable environment is tried less and less often, up to a limit", async () => {
  const f = setup();
  const waits: number[] = [];
  f.monitor.check(["a"]);
  await f.started()[0].fail(new Error("refused"));
  for (let i = 0; i < 5; i++) {
    let waited = 0;
    for (;;) {
      f.monitor.check(["a"]);
      const [r] = f.started();
      if (r) {
        assert.ok(r.fresh, "a retry must not read the browser's copy");
        await r.answer({
          ...facts(0),
          state: "unreachable",
          error: "refused",
        });
        break;
      }
      f.advance(1000);
      waited += 1;
    }
    waits.push(waited);
  }
  assert.deepEqual(waits, [30, 60, 120, 120, 120]);
  assert.equal(f.shown().a.failure, "refused");
  // An answer starts over: read at every check, and 30 s after a failure.
  f.monitor.check(["a"], true);
  await f.started()[0].answer({ ...facts(2), state: "connected" });
  assert.equal(f.shown().a.failure, undefined);
  f.monitor.check(["a"]);
  await f.started()[0].fail(new Error("refused"));
  f.advance(options.retryMs - 1);
  f.monitor.check(["a"]);
  assert.equal(f.started().length, 0);
  f.advance(1);
  f.monitor.check(["a"]);
  assert.equal(f.started().length, 1);
});

test("the last known health stays, with its own time", async () => {
  const f = setup();
  f.monitor.check(["a", "b"]);
  const [a, b] = f.started();
  const read = f.now();
  await a.answer(facts(3));
  // Core still knows facts of b that this browser never saw.
  await b.answer(
    { ...facts(7), state: "unreachable", stale: true, error: "gone" },
    read - 60_000,
  );
  assert.equal(f.shown().b.health?.running, 7);
  assert.equal(f.shown().b.healthAt, read - 60_000);
  assert.equal(f.shown().b.failure, "gone");
  f.advance(15_000);
  f.monitor.check(["a"]);
  // Without facts from Core, the ones seen before stay.
  await f
    .started()[0]
    .answer({ state: "unreachable", error: "gone" } as HealthAnswer);
  assert.equal(f.shown().a.health?.running, 3);
  assert.equal(f.shown().a.healthAt, read);
  assert.equal(f.shown().a.checkedAt, f.now());
  assert.equal(f.shown().a.failure, "gone");
});

test("Refresh reads every environment now, also one in flight or waiting", async () => {
  const f = setup();
  f.monitor.check(["down", "busy"]);
  const [down, busy] = f.started();
  await down.fail(new Error("refused"));
  f.monitor.check(["down", "busy"], true);
  assert.deepEqual(
    f.started().map((r) => r.id),
    ["down"],
  );
  // The read in flight began before the refresh: it runs once more.
  await busy.answer(facts(1));
  assert.deepEqual(
    f.started().map((r) => [r.id, r.fresh]),
    [["busy", true]],
  );
});

test("Refresh does not make the next wait longer", async () => {
  const f = setup();
  f.monitor.check(["a"]);
  await f.started()[0].fail(new Error("refused"));
  for (let i = 0; i < 3; i++) {
    f.monitor.check(["a"], true);
    await f.started()[0].fail(new Error("refused"));
  }
  f.advance(options.retryMs);
  f.monitor.check(["a"]);
  assert.equal(f.started().length, 1);
});

test("a removed environment, and everything at sign-out, is dropped", async () => {
  const f = setup();
  f.monitor.check(["a", "b"]);
  const [a, b] = f.started();
  await a.answer(facts(1));
  f.monitor.check(["b"]);
  assert.deepEqual(Object.keys(f.shown()), ["b"]);
  f.monitor.stop();
  assert.ok(b.signal.aborted);
  await b.answer(facts(1));
  assert.deepEqual(f.shown(), {});
  assert.equal(f.timers.size, 0);
});

test("the settings set the limits, with defaults", () => {
  assert.deepEqual(healthOptions({}), {
    timeoutMs: 5000,
    retryMs: 30_000,
    retryMaxMs: 300_000,
  });
  const o = healthOptions({ healthRetrySeconds: 600, healthTimeoutSeconds: 9 });
  assert.deepEqual(o, {
    timeoutMs: 9000,
    retryMs: 600_000,
    retryMaxMs: 600_000,
  });
  assert.equal(retryDelay(1000, options), options.retryMaxMs);
});

test("a shorter limit also applies to a wait under way", async () => {
  const f = setup();
  f.monitor.check(["a"]);
  await f.started()[0].fail(new Error("refused"));
  f.advance(10_000);
  f.monitor.check(["a"]);
  assert.equal(f.started().length, 0);
  f.monitor.configure({ ...options, retryMs: 10_000 });
  f.monitor.check(["a"]);
  assert.equal(f.started().length, 1);
});
