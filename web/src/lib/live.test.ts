import { assert, test } from "../modules/observe/lib/testing";
import { changeKeys, LiveFeed, matches } from "./live";

// fake is an EventSource the test drives.
function fake() {
  const handlers: Record<string, ((e: { data?: string }) => void)[]> = {};
  const s = {
    readyState: 0,
    closed: false,
    onerror: null as ((e: unknown) => void) | null,
    addEventListener(type: string, fn: (e: { data?: string }) => void) {
      (handlers[type] ??= []).push(fn);
    },
    close() {
      s.closed = true;
      s.readyState = 2;
    },
    emit(type: string, data?: unknown) {
      if (type === "open") s.readyState = 1;
      handlers[type]?.forEach((fn) =>
        fn({ data: data === undefined ? undefined : JSON.stringify(data) }),
      );
    },
  };
  return s;
}

// harness builds a feed with fake streams, timers and visibility.
function harness() {
  const sources: ReturnType<typeof fake>[] = [];
  const timers: { fn: () => void; ms: number; done: boolean }[] = [];
  let hidden = false,
    onVis = () => {};
  const f = new LiveFeed({
    open: () => {
      const s = fake();
      sources.push(s);
      return s;
    },
    hidden: () => hidden,
    onVisibility: (fn) => (onVis = fn),
    setTimer: (fn, ms) => {
      const t = { fn, ms, done: false };
      timers.push(t);
      return t;
    },
    clearTimer: (t) => t && ((t as { done: boolean }).done = true),
  });
  return {
    f,
    sources,
    last: () => sources[sources.length - 1],
    // run fires pending timers of at least ms.
    run(ms = 0) {
      for (const t of timers.splice(0))
        if (!t.done && t.ms >= ms) t.fn();
        else if (!t.done) timers.push(t);
    },
    hide(h: boolean) {
      hidden = h;
      onVis();
    },
  };
}

test("keys match a path and what is below it, not siblings", () => {
  assert.ok(
    matches("api:/vulnerabilities/plans/a", "api:/vulnerabilities/plans/a"),
  );
  assert.ok(
    matches(
      "api:/vulnerabilities/plans/a",
      "api:/vulnerabilities/plans/a/review",
    ),
  );
  assert.ok(
    matches("api:/vulnerabilities/plans", "api:/vulnerabilities/plans/a"),
  );
  assert.ok(
    !matches("api:/vulnerabilities/plans/a", "api:/vulnerabilities/plans/ab"),
  );
  assert.ok(
    !matches(
      "api:/vulnerabilities/plans/a/review",
      "api:/vulnerabilities/plans/a",
    ),
  );
  assert.ok(matches("job@vulnerability-*", "job@vulnerability-dryrun:p1"));
  assert.deepEqual(changeKeys({ kind: "job", id: "j1", resource: "r:1" }), [
    "job:j1",
    "job@r:1",
  ]);
  assert.deepEqual(changeKeys({ kind: "api", id: "/x/1" }), ["api:/x/1"]);
});

test("a matching change fires its subscribers only", () => {
  const h = harness();
  const fired: string[] = [];
  h.f.subscribe(["api:/vulnerabilities/plans/a"], () => fired.push("plan"));
  h.f.subscribe(["job@vulnerability-remediation:a"], () => fired.push("runs"));
  h.f.subscribe(["api:/stacks"], () => fired.push("stacks"));
  assert.equal(h.sources.length, 1, "one stream for the tab");
  h.last().emit("open");
  assert.deepEqual(fired, [], "the first open is not a resync");
  h.last().emit("change", [
    { kind: "api", id: "/vulnerabilities/plans/a/review" },
  ]);
  h.last().emit("change", [
    { kind: "job", id: "j1", resource: "vulnerability-remediation:a" },
  ]);
  assert.deepEqual(fired, ["plan", "runs"]);
});

test("resync and reopening fire everyone", () => {
  const h = harness();
  let n = 0;
  h.f.subscribe(["api:/a"], () => n++);
  h.f.subscribe(["api:/b"], () => n++);
  h.last().emit("open");
  h.last().emit("resync");
  assert.equal(n, 2);
  // The browser reconnects by itself after a network error and opens again.
  h.last().emit("open");
  assert.equal(n, 4);
});

test("a refused stream goes down, retries with backoff and polls meanwhile", () => {
  const h = harness();
  const states: string[] = [];
  h.f.watch((s) => states.push(s));
  h.f.subscribe(["api:/a"], () => {});
  const first = h.last();
  first.readyState = 2;
  first.onerror?.({});
  assert.equal(h.f.status, "down");
  h.run(1000);
  assert.equal(h.sources.length, 2, "reconnected");
  h.last().emit("open");
  assert.deepEqual(states, ["off", "connecting", "down", "connecting", "live"]);
});

test("a stream that never opens is treated as down", () => {
  const h = harness();
  h.f.subscribe(["api:/a"], () => {});
  h.run(10_000);
  assert.equal(h.f.status, "down");
});

test("the last unsubscribe and a long-hidden tab close the stream", () => {
  const h = harness();
  const off = h.f.subscribe(["api:/a"], () => {});
  h.last().emit("open");
  h.hide(true);
  h.run(60_000);
  assert.ok(h.sources[0].closed, "closed while hidden");
  let n = 0;
  h.f.subscribe(["api:/b"], () => n++);
  assert.equal(h.sources.length, 1, "no stream while hidden");
  h.hide(false);
  assert.equal(h.sources.length, 2, "reopened when shown");
  h.last().emit("open");
  assert.equal(n, 1, "views refetch after being hidden");
  off();
  assert.ok(!h.last().closed);
  h.f.subscribe(["api:/c"], () => {})();
});

test("reopening after every view left does not refetch the new views", () => {
  const h = harness();
  let first = 0,
    second = 0;
  const off = h.f.subscribe(["api:/a"], () => first++);
  h.last().emit("open");
  off();
  assert.ok(h.last().closed);
  h.f.subscribe(["api:/a"], () => second++);
  h.last().emit("open");
  assert.equal(first, 0);
  assert.equal(second, 0);
  // A reconnect while it is still followed does refetch.
  h.last().emit("open");
  assert.equal(second, 1);
});
