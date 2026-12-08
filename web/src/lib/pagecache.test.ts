import { assert, test } from "../modules/observe/lib/testing";
import {
  affects,
  DEFAULT_MAX_AGE,
  PageCache,
  permissionChange,
  SIGNALLED_MAX_AGE,
  signalled,
  stateInfo,
} from "./pagecache";
import { changeKeys } from "./live";
import { remembered } from "./remember";
import { ageNote, asOf } from "./asof";

const containers = "/environments/s1/containers/page?q=&offset=0";

// harness is a cache with a fake API, clock, tab and timers.
function harness(
  o: {
    maxEntries?: number;
    maxBytes?: number;
    headers?: Record<string, string>;
  } = {},
) {
  let now = 1_000_000,
    hidden = false,
    seq = 0;
  const calls: string[] = [];
  const answers = new Map<string, () => unknown>();
  const timers = new Map<number, { at: number; fn: () => void }>();
  const c = new PageCache({
    fetch: async (path) => {
      calls.push(path);
      await Promise.resolve();
      const answer = answers.get(path);
      const data = answer ? answer() : { path, n: calls.length };
      const h = o.headers ?? {};
      return { data, headers: { get: (n: string) => h[n] ?? null } };
    },
    now: () => now,
    hidden: () => hidden,
    setTimer: (fn, ms) => {
      timers.set(++seq, { at: now + ms, fn });
      return seq;
    },
    clearTimer: (t) => timers.delete(t as number),
    maxEntries: o.maxEntries,
    maxBytes: o.maxBytes,
  });
  c.setScope("u1:admin");
  return {
    c,
    calls,
    answers,
    advance(ms: number) {
      now += ms;
      for (const [id, t] of [...timers])
        if (t.at <= now) {
          timers.delete(id);
          t.fn();
        }
    },
    hide(h: boolean) {
      hidden = h;
    },
  };
}

// settle lets the fake reads finish.
const settle = async () => {
  for (let i = 0; i < 5; i++) await Promise.resolve();
};

// mount is a page on screen following path, as useCached does.
function mount(c: PageCache, path: string, maxAge?: number) {
  let renders = 0;
  const stop = c.watch(path, () => renders++, maxAge);
  return { stop, renders: () => renders };
}

test("a first read loads; going back shows the cache without a read", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  assert.equal(h.c.snapshot(containers).loading, true, "nothing to show yet");
  await settle();
  assert.equal(h.calls.length, 1);
  assert.ok(h.c.snapshot(containers).data);
  page.stop();
  // Images, Volumes, Networks, then back to Containers a minute later.
  h.advance(60_000);
  const again = mount(h.c, containers);
  const snap = h.c.snapshot(containers);
  assert.equal(snap.loading, false, "no loading state");
  assert.ok(snap.data, "the rows show at once");
  await settle();
  assert.equal(h.calls.length, 1, "no read without a signal");
  again.stop();
});

test("a signal marks a page stale; it reads again when shown", async () => {
  const h = harness();
  mount(h.c, containers).stop();
  await settle();
  h.c.changes([
    {
      kind: "state",
      id: "/environments/s1/containers",
      resource: "containers",
    },
  ]);
  await settle();
  assert.equal(h.calls.length, 1, "not on screen: only marked stale");
  const page = mount(h.c, containers);
  assert.equal(h.c.snapshot(containers).loading, false, "old rows show");
  assert.ok(h.c.snapshot(containers).data);
  await settle();
  assert.equal(h.calls.length, 2, "read again in the background");
  page.stop();
});

test("a page on screen updates in place when a signal arrives", async () => {
  const h = harness();
  let n = 0;
  h.answers.set(containers, () => ({ items: ++n }));
  const page = mount(h.c, containers);
  await settle();
  assert.deepEqual(h.c.snapshot(containers).data, { items: 1 });
  h.c.changes([{ kind: "api", id: "/environments/s1/containers/abc/stop" }]);
  // No loading flash while it reads.
  assert.equal(h.c.snapshot(containers).loading, false);
  await settle();
  assert.deepEqual(h.c.snapshot(containers).data, { items: 2 });
  assert.ok(page.renders() >= 2);
  page.stop();
});

test("a hidden tab only marks stale and reads when shown", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  await settle();
  h.hide(true);
  h.c.changes([
    {
      kind: "state",
      id: "/environments/s1/containers",
      resource: "containers",
    },
  ]);
  await settle();
  assert.equal(h.calls.length, 1);
  h.hide(false);
  h.c.shown();
  await settle();
  assert.equal(h.calls.length, 2);
  page.stop();
});

test("identical reads in flight are shared", async () => {
  const h = harness();
  const a = mount(h.c, containers);
  const b = mount(h.c, containers);
  const got = await Promise.all([h.c.get(containers), h.c.get(containers)]);
  assert.equal(h.calls.length, 1);
  assert.deepEqual(got[0], got[1]);
  a.stop();
  b.stop();
});

test("unsignalled data reads again after its maximum age", async () => {
  const h = harness();
  const path = "/service-logs/sources";
  assert.ok(!signalled(path));
  await h.c.get(path);
  await h.c.get(path);
  assert.equal(h.calls.length, 1, "fresh");
  h.advance(DEFAULT_MAX_AGE);
  await h.c.get(path);
  assert.equal(h.calls.length, 2, "too old");
});

test("signalled data waits for a signal, with a slow fallback", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  await settle();
  h.advance(DEFAULT_MAX_AGE);
  h.c.sweep();
  await settle();
  assert.equal(h.calls.length, 1, "a signal covers it");
  h.advance(SIGNALLED_MAX_AGE);
  h.c.sweep();
  await settle();
  assert.equal(h.calls.length, 2, "the fallback");
  page.stop();
});

test("while the stream is down, focus reads the page again", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  await settle();
  h.c.focus();
  await settle();
  assert.equal(h.calls.length, 1, "the stream is up: focus does nothing");
  h.c.setDown(true);
  h.c.focus();
  await settle();
  assert.equal(h.calls.length, 2);
  page.stop();
});

test("a resync marks everything stale", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  await h.c.get("/settings");
  await settle();
  h.c.changes(null);
  await settle();
  assert.equal(h.calls.length, 3, "the page on screen read again");
  await h.c.get("/settings");
  assert.equal(h.calls.length, 4, "the other on its next read");
  page.stop();
});

test("an action's own change shows at once", async () => {
  const h = harness();
  h.answers.set("/environments/s1/networks", () => [{ id: "a" }, { id: "b" }]);
  const page = mount(h.c, "/environments/s1/networks");
  await settle();
  h.c.set<{ id: string }[]>("/environments/s1/networks", (old) =>
    old?.filter((n) => n.id !== "a"),
  );
  assert.deepEqual(h.c.snapshot("/environments/s1/networks").data, [
    { id: "b" },
  ]);
  page.stop();
});

test("the cache is bounded in entries and bytes", async () => {
  const h = harness({ maxEntries: 3 });
  for (let i = 0; i < 6; i++) await h.c.get("/x/" + i);
  assert.equal(h.c.size.entries, 3);
  assert.ok(h.c.snapshot("/x/5").data, "the latest stay");
  assert.equal(h.c.snapshot("/x/0").data, undefined, "the oldest go");
  const big = harness({ maxBytes: 100 });
  for (let i = 0; i < 6; i++) await big.c.get("/x/" + i);
  assert.ok(big.c.size.bytes <= 100, `${big.c.size.bytes} bytes`);
  assert.ok(big.c.size.entries < 6);
  // A page on screen is never dropped.
  const held = harness({ maxEntries: 1 });
  const page = mount(held.c, containers);
  await settle();
  await held.c.get("/x/1");
  assert.ok(held.c.snapshot(containers).data);
  page.stop();
});

test("sign-out, another person and a permission change clear it", async () => {
  const h = harness();
  await h.c.get("/settings");
  h.c.setScope("u1:admin", "w2");
  assert.ok(h.c.snapshot("/settings").data === undefined, "per workspace");
  h.c.setScope("u1:admin");
  assert.ok(h.c.snapshot("/settings").data, "same person, same workspace");
  h.c.setScope("u2:viewer");
  assert.equal(h.c.snapshot("/settings").data, undefined, "another person");
  assert.equal(h.c.size.entries, 0);
  assert.equal(remembered("anything"), undefined);
  await h.c.get("/settings");
  h.c.changes([{ kind: "api", id: "/iam/roles/r1/assignments" }]);
  assert.equal(h.c.size.entries, 0, "permissions changed");
  await h.c.get("/settings");
  h.c.setScope("");
  assert.equal(h.c.size.entries, 0, "signed out");
});

test("a refused read drops what was shown", async () => {
  const h = harness();
  const page = mount(h.c, "/settings");
  await settle();
  h.answers.set("/settings", () => {
    throw Object.assign(new Error("Forbidden"), { status: 403 });
  });
  h.c.changes([{ kind: "api", id: "/settings" }]);
  await settle();
  assert.equal(h.c.snapshot("/settings").data, undefined);
  assert.ok(h.c.snapshot("/settings").error);
  page.stop();
});

test("a failed read keeps the last known data with the error", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  await settle();
  h.answers.set(containers, () => {
    throw Object.assign(new Error("Bad gateway"), { status: 502 });
  });
  await h.c.reload(containers);
  const snap = h.c.snapshot(containers);
  assert.ok(snap.data);
  assert.ok(snap.error);
  page.stop();
});

test("503 with Retry-After waits for the Server and retries by itself", async () => {
  const h = harness();
  let answered = false;
  h.answers.set(containers, () => {
    if (!answered)
      throw Object.assign(new Error("s1 has not answered yet"), {
        status: 503,
        retryAfter: 2,
      });
    return { items: [] };
  });
  const page = mount(h.c, containers);
  await settle();
  let snap = h.c.snapshot(containers);
  assert.equal(snap.waiting, true);
  assert.equal(snap.error, null, "not an error");
  assert.equal(snap.loading, false);
  answered = true;
  h.advance(2000);
  await settle();
  snap = h.c.snapshot(containers);
  assert.equal(snap.waiting, false);
  assert.deepEqual(snap.data, { items: [] });
  assert.equal(h.calls.length, 2);
  page.stop();
});

test("state headers give the age and the Server's problem", async () => {
  const info = stateInfo(
    {
      get: (n) =>
        (
          ({
            "X-WMI-State-Source": "cache",
            "X-WMI-State-At": "2020-01-01T00:00:00Z",
            "X-WMI-State-Age": "90",
            "X-WMI-State-Error": "dial tcp: timeout",
          }) as Record<string, string>
        )[n] ?? null,
    },
    500_000,
  );
  assert.deepEqual(info, {
    source: "cache",
    at: 410_000,
    error: "dial tcp: timeout",
  });
  assert.equal(stateInfo({ get: () => null }, 1), null);
  const h = harness({
    headers: { "X-WMI-State-Source": "cache", "X-WMI-State-Age": "3" },
  });
  await h.c.get(containers);
  assert.equal(h.c.snapshot(containers).state?.source, "cache");
});

test("changes map to the reads they cover", () => {
  const state = (resource: string) => ({
    kind: "state",
    id: `/environments/s1/${resource === "host" ? "host" : resource}`,
    resource,
  });
  // A Server's state covers its page and paged reads.
  assert.ok(affects(state("containers"), containers));
  assert.ok(affects(state("containers"), "/environments/s1/containers"));
  // Container counts show on Images, Volumes and health.
  assert.ok(affects(state("containers"), "/environments/s1/images"));
  assert.ok(affects(state("containers"), "/environments/s1/volumes"));
  assert.ok(affects(state("containers"), "/environments/s1/health"));
  assert.ok(affects(state("host"), "/environments/s1/health"));
  assert.ok(!affects(state("images"), containers));
  assert.ok(!affects(state("networks"), "/environments/s1/volumes"));
  assert.ok(
    !affects(state("volumes"), "/environments/s1/volumes?sizes=true"),
    "measured sizes are not measured again on every change",
  );
  assert.ok(
    affects(
      { kind: "api", id: "/environments/s1/volumes/v1" },
      "/environments/s1/volumes?sizes=true",
    ),
  );
  assert.ok(
    !affects(
      { kind: "api", id: "/environments/s1/containers/abc/stop" },
      "/environments/s1/volumes?sizes=true",
    ),
  );
  assert.ok(!affects(state("containers"), "/environments/s2/containers"));
  // A write to a Server: Core forgets its whole state.
  const write = { kind: "api", id: "/environments/s1/containers/abc/stop" };
  assert.ok(affects(write, containers));
  assert.ok(affects(write, "/environments/s1/images"));
  assert.ok(!affects(write, "/environments/s2/images"));
  // Other writes cover their path, what is above and what is below.
  assert.ok(affects({ kind: "api", id: "/stacks/a/deploy" }, "/stacks"));
  assert.ok(affects({ kind: "api", id: "/stacks" }, "/stacks/a"));
  assert.ok(!affects({ kind: "api", id: "/stacks/a" }, "/stacks/ab"));
  assert.ok(!affects({ kind: "job", id: "j1" }, "/stacks"));
  assert.ok(permissionChange({ kind: "api", id: "/me/elevations/e1" }));
  assert.ok(!permissionChange({ kind: "api", id: "/stacks" }));
  // useLive keys follow state changes too.
  assert.deepEqual(changeKeys(state("containers")), [
    "api:/environments/s1/containers",
    "state:/environments/s1/containers",
  ]);
  assert.ok(signalled("/environments/s1/volumes"));
  assert.ok(!signalled("/environments/s1/volumes?sizes=true"));
  assert.ok(!signalled("/environments/s1/containers/abc/logs"));
});

test("the age shows only when the data is old or the Server failed", () => {
  const now = Date.parse("2026-12-08T12:00:00");
  assert.equal(ageNote(now - 10_000, "", now), null, "recent");
  assert.equal(ageNote(undefined, "", now), null, "not Server state");
  const old = ageNote(now - 5 * 60_000, "", now);
  assert.match(old?.text ?? "", /^As Of /);
  const failing = ageNote(now - 5_000, "timeout", now);
  assert.equal(failing?.problem, "timeout", "a problem shows at once");
  assert.doesNotMatch(asOf(now - 5_000, now), /2026/, "today: time only");
  assert.match(asOf(now - 3 * 86_400_000, now), /\d/, "older: with the date");
});

test("a page on screen reads again after a clear, and stops when left", async () => {
  const h = harness();
  const page = mount(h.c, containers);
  await settle();
  h.c.changes([{ kind: "api", id: "/iam/groups/g1" }]);
  await settle();
  assert.equal(h.calls.length, 2, "read again in the new state");
  page.stop();
  h.c.changes(null);
  await settle();
  assert.equal(h.calls.length, 2, "no longer followed");
});
