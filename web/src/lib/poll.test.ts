import { assert, test } from "../modules/observe/lib/testing";
import { poll, type PollEnv } from "./poll";

// A fake clock and tab: advance(ms) fires due timers in order.
function fakeEnv() {
  let now = 0,
    hidden = false,
    seq = 0;
  const timers = new Map<number, { at: number; fn: () => void }>();
  const listeners = new Set<() => void>();
  const env: PollEnv = {
    hidden: () => hidden,
    onVisibility: (fn) => {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    now: () => now,
    setTimer: (fn, ms) => {
      timers.set(++seq, { at: now + ms, fn });
      return seq;
    },
    clearTimer: (t) => timers.delete(t as number),
  };
  return {
    env,
    listeners,
    timers,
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
    setHidden(h: boolean) {
      hidden = h;
      listeners.forEach((fn) => fn());
    },
  };
}

test("polls every interval while visible", () => {
  const f = fakeEnv();
  let calls = 0;
  poll(() => calls++, 1000, f.env);
  f.advance(999);
  assert.equal(calls, 0);
  f.advance(1);
  assert.equal(calls, 1);
  f.advance(3000);
  assert.equal(calls, 4);
});

test("pauses while hidden and reads once when shown if a read fell due", () => {
  const f = fakeEnv();
  let calls = 0;
  poll(() => calls++, 1000, f.env);
  f.advance(1000);
  assert.equal(calls, 1);
  f.setHidden(true);
  assert.equal(f.timers.size, 0, "no timer runs while hidden");
  f.advance(10_000);
  assert.equal(calls, 1);
  f.setHidden(false);
  assert.equal(calls, 2, "one read on becoming visible");
  f.advance(999);
  assert.equal(calls, 2);
  f.advance(1);
  assert.equal(calls, 3, "then the usual interval");
});

test("a short absence waits for the read that is due", () => {
  const f = fakeEnv();
  let calls = 0;
  poll(() => calls++, 1000, f.env);
  f.advance(200);
  f.setHidden(true);
  f.advance(300);
  f.setHidden(false);
  assert.equal(calls, 0, "nothing fell due");
  f.advance(499);
  assert.equal(calls, 0);
  f.advance(1);
  assert.equal(calls, 1);
});

test("starting hidden waits until shown", () => {
  const f = fakeEnv();
  f.setHidden(true);
  let calls = 0;
  poll(() => calls++, 1000, f.env);
  f.advance(5000);
  assert.equal(calls, 0);
  f.setHidden(false);
  assert.equal(calls, 1);
});

test("stop ends the timer and the listener", () => {
  const f = fakeEnv();
  let calls = 0;
  const stop = poll(() => calls++, 1000, f.env);
  stop();
  f.advance(5000);
  f.setHidden(true);
  f.setHidden(false);
  assert.equal(calls, 0);
  assert.equal(f.timers.size, 0);
  assert.equal(f.listeners.size, 0);
});

test("a failing read keeps polling", async () => {
  const f = fakeEnv();
  let calls = 0;
  poll(
    () => {
      calls++;
      return Promise.reject(new Error("offline"));
    },
    1000,
    f.env,
  );
  f.advance(2000);
  assert.equal(calls, 2);
  await Promise.resolve();
});
