// The list state model: placeholders until an answer, empty only after a
// successful one, stale data kept after a failure, late answers dropped.
import { assert, test } from "../modules/observe/lib/testing";
import {
  isEngine,
  knownSnapshot,
  LatestRead,
  listState,
  timeoutText,
} from "./liststate";
import { PageCache, type Snapshot } from "./pagecache";

const none: Snapshot<string[]> = {
  data: undefined,
  error: null,
  waiting: false,
  loading: false,
  fetchedAt: 0,
  state: null,
};
const phase = (s: Partial<Snapshot<string[]>>, o = {}) =>
  listState({ ...none, ...s }, o).phase;

// deferred is an answer the test gives when it chooses.
function deferred<T>() {
  let resolve!: (v: T) => void, reject!: (e: unknown) => void;
  const promise = new Promise<T>((a, b) => {
    resolve = a;
    reject = b;
  });
  return { promise, resolve, reject };
}

test("nothing read yet is loading, never empty", () => {
  assert.equal(phase({}), "loading");
  assert.equal(phase({ loading: true }), "loading");
  assert.equal(phase({ waiting: true }), "waiting");
});

test("empty needs a successful answer", () => {
  assert.equal(phase({ data: [] }), "empty");
  assert.equal(phase({ data: ["a"] }), "loaded");
  assert.equal(phase({ error: new Error("no") }), "error");
  assert.equal(
    listState({ ...none, data: { items: [], total: 0 } } as never).phase,
    "empty",
  );
  // The previous filter's empty answer says nothing about this filter.
  assert.equal(phase({ data: [], kept: true, loading: true }), "loading");
});

test("not configured is its own state", () => {
  assert.equal(phase({ data: [] }, { configured: false }), "not-configured");
});

test("a failure keeps the data and marks it stale", () => {
  assert.deepEqual(
    listState({ ...none, data: ["a"], error: new Error("no") }),
    { phase: "loaded", stale: true, refreshing: false },
  );
  assert.deepEqual(listState({ ...none, data: ["a"], loading: true }), {
    phase: "loaded",
    stale: false,
    refreshing: true,
  });
});

test("the frame's empty list is empty only once the API says so", () => {
  type E = { kind: string };
  const asked = (s: Partial<Snapshot<E[]>>) => ({ ...none, ...s }) as never;
  const at = (known: E[], s: Partial<Snapshot<E[]>>) =>
    listState(knownSnapshot(known, asked(s), isEngine)).phase;
  assert.equal(at([], {}), "loading");
  assert.equal(at([], { data: [] }), "empty");
  assert.equal(at([], { data: [{ kind: "kubernetes" }] }), "empty");
  // Read, but not handed to the page yet.
  assert.equal(at([], { data: [{ kind: "docker" }] }), "loading");
  assert.equal(at([], { error: new Error("no") }), "error");
  assert.equal(at([{ kind: "docker" }], {}), "loaded");
});

test("pending keeps the previous data with its time", async () => {
  let now = 1000;
  const r = new LatestRead<string[]>(undefined, () => now);
  assert.equal(listState(r.snapshot("a")).phase, "loading");
  await r.run("a", async () => ["one"]);
  now = 5000;
  const next = deferred<string[]>();
  const running = r.run("a", () => next.promise);
  assert.deepEqual(r.snapshot("a").data, ["one"]);
  assert.equal(r.snapshot("a").fetchedAt, 1000);
  assert.equal(r.startedAt, 5000);
  assert.equal(listState(r.snapshot("a")).refreshing, true);
  next.resolve(["two"]);
  await running;
  assert.deepEqual(r.snapshot("a").data, ["two"]);
  assert.equal(r.snapshot("a").fetchedAt, 5000);
  assert.equal(r.startedAt, 0);
});

test("a failure keeps the last good data, and retry works", async () => {
  const r = new LatestRead<string[]>();
  let down = false;
  const load = async () => {
    if (down) throw new Error("down");
    return ["row"];
  };
  await r.run("a", load);
  down = true;
  await r.run("a", load);
  const s = listState(r.snapshot("a"));
  assert.equal(s.phase, "loaded");
  assert.equal(s.stale, true);
  assert.deepEqual(r.snapshot("a").data, ["row"]);
  down = false;
  await r.retry();
  assert.equal(listState(r.snapshot("a")).stale, false);
  assert.equal(r.snapshot("a").error, null);
});

test("a first failure is an error, then retry loads", async () => {
  const r = new LatestRead<string[]>();
  let tries = 0;
  await r.run("a", async () => {
    if (!tries++) throw new Error("down");
    return ["row"];
  });
  assert.equal(listState(r.snapshot("a")).phase, "error");
  await r.retry();
  assert.equal(listState(r.snapshot("a")).phase, "loaded");
});

test("a late answer to the previous filter is dropped", async () => {
  const r = new LatestRead<string[]>();
  const slow = deferred<string[]>(),
    fast = deferred<string[]>();
  let gaveUp = false;
  const first = r.run("open", (signal) => {
    signal.addEventListener("abort", () => (gaveUp = true));
    return slow.promise;
  });
  const second = r.run("resolved", () => fast.promise);
  assert.equal(gaveUp, true, "the first request is aborted");
  fast.resolve(["resolved"]);
  await second;
  slow.resolve(["open"]);
  await first;
  assert.deepEqual(r.snapshot("resolved").data, ["resolved"]);
  // A late failure is dropped too.
  const failing = deferred<string[]>();
  const third = r.run("x", () => failing.promise);
  await r.run("resolved", async () => ["again"]);
  failing.reject(new Error("late"));
  await third;
  assert.equal(r.snapshot("resolved").error, null);
});

test("another filter keeps the rows while it is read, not after it fails", async () => {
  const r = new LatestRead<string[]>();
  await r.run("open", async () => ["row"]);
  // Before the request starts (typing has not stopped) and while it runs.
  assert.equal(r.snapshot("all").kept, true);
  assert.equal(listState(r.snapshot("all")).phase, "loaded");
  const answer = deferred<string[]>();
  const running = r.run("all", () => answer.promise);
  assert.deepEqual(r.snapshot("all").data, ["row"]);
  answer.reject(new Error("down"));
  await running;
  assert.equal(r.snapshot("all").data, undefined);
  assert.equal(listState(r.snapshot("all")).phase, "error");
});

test("Show More adds to the same question; its failure keeps the rows", async () => {
  const r = new LatestRead<string[]>();
  await r.run("a", async () => ["1"]);
  await r.run("a", async (_, had) => [...(had ?? []), "2"]);
  assert.deepEqual(r.snapshot("a").data, ["1", "2"]);
  await r.run("a", async () => {
    throw new Error("down");
  });
  assert.deepEqual(r.snapshot("a").data, ["1", "2"]);
});

test("a read over its time limit fails, is aborted, and can be retried", async () => {
  const r = new LatestRead<string[]>();
  let aborted = false,
    answer: Promise<string[]> = new Promise(() => {});
  await r.run(
    "a",
    (signal) => {
      signal.addEventListener("abort", () => (aborted = true));
      return answer;
    },
    20,
  );
  assert.equal(aborted, true);
  assert.equal((r.snapshot("a").error as Error).message, timeoutText(20));
  assert.equal(r.snapshot("a").loading, false);
  answer = Promise.resolve(["row"]);
  await r.retry();
  assert.deepEqual(r.snapshot("a").data, ["row"]);
});

test("stop drops an answer that arrives after the page is left", async () => {
  let drawn = 0;
  const r = new LatestRead<string[]>(() => drawn++);
  const answer = deferred<string[]>();
  const running = r.run("a", () => answer.promise);
  r.stop();
  drawn = 0;
  answer.resolve(["late"]);
  await running;
  assert.equal(drawn, 0);
  assert.equal(r.snapshot("a").data, undefined);
});

test("the page cache keeps each path's answer to itself", async () => {
  const slow = deferred<string[]>();
  const c = new PageCache({
    fetch: async (path) => ({
      data: path === "/list?q=old" ? await slow.promise : ["new"],
      headers: { get: () => null },
    }),
    now: () => 1000,
    hidden: () => false,
    setTimer: () => 0,
    clearTimer: () => {},
  });
  c.setScope("u1:admin");
  const late = c.get("/list?q=old");
  await c.get("/list?q=new");
  slow.resolve(["old"]);
  await late;
  assert.deepEqual(c.snapshot("/list?q=new").data, ["new"]);
});
