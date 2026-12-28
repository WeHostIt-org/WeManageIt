import { assert, test } from "../observe/lib/testing";
import {
  blockingTree,
  byteRate,
  duration,
  filterSessions,
  groupSessions,
  milliseconds,
  series,
  sessionState,
  sortStatements,
  xidUse,
  type Session,
  type Statement,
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
  valkeyMemory,
  persistence,
  sortCommands,
  groupClients,
  micros,
  kbps,
  databaseHash,
  routeFromHash,
  corePostgresID,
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
    "Waiting for the First Sample",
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

const session = (over: Partial<Session>): Session => ({
  pid: 1,
  user: "app",
  database: "shop",
  application: "",
  backendType: "client backend",
  state: "active",
  querySeconds: 1,
  transactionSeconds: 1,
  stateSeconds: 1,
  query: "SELECT ?",
  ...over,
});

test("thresholds and locks are told in words before plain states", () => {
  assert.deepEqual(sessionState(session({ flags: ["long-query"] })), [
    "Long Running",
    "warn",
  ]);
  assert.deepEqual(
    sessionState(
      session({ state: "idle in transaction", flags: ["idle-in-transaction"] }),
    ),
    ["Idle in Transaction Too Long", "warn"],
  );
  assert.deepEqual(sessionState(session({ blockedBy: [7] })), [
    "Blocked",
    "bad",
  ]);
  assert.deepEqual(sessionState(session({ state: "" })), [
    "Not Readable",
    "unknown",
  ]);
  assert.deepEqual(sessionState(session({ state: "idle" })), [
    "Idle",
    "neutral",
  ]);
});

test("the blocking tree starts at the holder and survives cycles and gaps", () => {
  const list = [
    session({ pid: 10, state: "idle in transaction" }),
    session({ pid: 11, blockedBy: [10] }),
    session({ pid: 12, blockedBy: [11] }),
    session({ pid: 13, blockedBy: [10] }),
  ];
  const tree = blockingTree(list);
  assert.equal(tree.length, 1);
  assert.equal(tree[0].pid, 10);
  assert.deepEqual(
    tree[0].children.map((c) => c.pid),
    [11, 13],
  );
  assert.equal(tree[0].children[0].children[0].pid, 12);
  // A blocker past the list's limit still roots its waiters.
  const gap = blockingTree([session({ pid: 20, blockedBy: [99] })]);
  assert.equal(gap[0].pid, 99);
  assert.equal(gap[0].session, undefined);
  // Two sessions waiting on each other show once, without looping.
  const cycle = blockingTree([
    session({ pid: 30, blockedBy: [31] }),
    session({ pid: 31, blockedBy: [30] }),
  ]);
  assert.equal(cycle.length, 1);
  assert.equal(cycle[0].children[0].children.length, 0);
  assert.deepEqual(blockingTree([session({})]), []);
});

test("sessions group by application with WeManageIt's own first", () => {
  const groups = groupSessions([
    session({ pid: 1, application: "shop" }),
    session({ pid: 2, application: "" }),
    session({ pid: 3, application: "wemanageit:jobs", weManageIt: true }),
    session({ pid: 4, application: "shop" }),
  ]);
  assert.deepEqual(
    groups.map((g) => [g.name, g.sessions.length]),
    [
      ["wemanageit:jobs", 1],
      ["shop", 2],
      ["No Application Name", 1],
    ],
  );
  const list = [
    session({ pid: 1, state: "idle" }),
    session({ pid: 2, state: "idle in transaction" }),
    session({ pid: 3, waitEventType: "Lock" }),
    session({ pid: 4, flags: ["long-query"] }),
  ];
  assert.deepEqual(
    filterSessions(list, "idle-tx").map((s) => s.pid),
    [2],
  );
  assert.deepEqual(
    filterSessions(list, "waiting").map((s) => s.pid),
    [3],
  );
  assert.deepEqual(
    filterSessions(list, "flagged").map((s) => s.pid),
    [4],
  );
  assert.equal(filterSessions(list, "all").length, 4);
});

test("statements sort and times read in words", () => {
  const st = (id: string, totalMs: number, meanMs: number, calls: number) =>
    ({ id, totalMs, meanMs, calls }) as Statement;
  const items = [st("a", 10, 5, 2), st("b", 30, 1, 30), st("c", 20, 20, 1)];
  assert.deepEqual(
    sortStatements(items, "total").map((s) => s.id),
    ["b", "c", "a"],
  );
  assert.deepEqual(
    sortStatements(items, "mean").map((s) => s.id),
    ["c", "a", "b"],
  );
  assert.deepEqual(
    sortStatements(items, "calls").map((s) => s.id),
    ["b", "a", "c"],
  );
  assert.equal(milliseconds(0.5), "0.50 ms");
  assert.equal(milliseconds(2500), "2.5 s");
  assert.equal(duration(4.25), "4.3 s");
  assert.equal(duration(185), "3 min 5 s");
  assert.equal(duration(null), "—");
  assert.equal(byteRate(2048), "2.0 KiB/s");
  assert.equal(byteRate(null), "—");
});

test("transaction ID age warns before wraparound, in words", () => {
  const limit = 2 ** 31;
  assert.equal(xidUse(1000, limit).state, undefined);
  assert.equal(xidUse(limit * 0.6, limit).state, "Watch");
  assert.equal(xidUse(limit * 0.8, limit).state, "Near Wraparound");
  assert.equal(xidUse(undefined, limit).text, "Unknown");
});

test("chart series keep gaps and failures as gaps", () => {
  const points = series(
    [
      sample({ rates: { transactions: 5 } }),
      sample({ rates: { transactions: null } }),
      sample({ ok: false }),
    ],
    (s) => s.rates?.transactions,
  );
  assert.deepEqual(
    points.map((p) => p.value),
    [5, null, null],
  );
});
test("only the newest good sample keeps its sessions", () => {
  const detail = {
    sessions: [],
    sessionsTotal: 0,
    readsAllSessions: true,
    standbys: [],
  };
  let list = remember([], sample({ postgres: detail }));
  list = remember(list, sample({ postgres: detail }));
  assert.equal(list[0].postgres, undefined);
  assert.ok(list[1].postgres);
  // A failed sample keeps the last good one's detail.
  list = remember(list, sample({ ok: false }));
  assert.ok(list[1].postgres);
});

test("Valkey memory warns well before full, in words", () => {
  assert.equal(valkeyMemory(600, 1000).state, undefined);
  assert.equal(valkeyMemory(700, 1000).state, "Filling");
  assert.equal(valkeyMemory(850, 1000).state, "Nearly Full");
  assert.equal(valkeyMemory(850, 1000).tone, "bad");
  assert.equal(valkeyMemory(850, 0).state, "No Limit");
  assert.equal(valkeyMemory(undefined, 1000).tone, "unknown");
});

test("persistence names a failed save", () => {
  assert.equal(persistence({ aof_enabled: "0" }).text, "Snapshots");
  assert.equal(
    persistence({ aof_enabled: "1", aof_last_write_status: "err" }).state,
    "Last Save Failed",
  );
  assert.equal(persistence({ rdb_last_bgsave_status: "ok" }).state, undefined);
});

test("commands sort by time, calls, time per call and rate", () => {
  const c = (
    name: string,
    calls: number,
    usec: number,
    cps: number | null,
  ) => ({
    name,
    calls,
    usec,
    usecPerCall: usec / calls,
    rejectedCalls: 0,
    failedCalls: 0,
    callsPerSecond: cps,
    usecPerSecond: null,
  });
  const list = [
    c("get", 100, 300, 2),
    c("set", 10, 900, null),
    c("hgetall", 5, 500, 9),
  ];
  assert.deepEqual(
    sortCommands(list, "time").map((x) => x.name),
    ["set", "hgetall", "get"],
  );
  assert.deepEqual(
    sortCommands(list, "calls").map((x) => x.name),
    ["get", "set", "hgetall"],
  );
  assert.deepEqual(
    sortCommands(list, "perCall").map((x) => x.name),
    ["hgetall", "set", "get"],
  );
  assert.deepEqual(
    sortCommands(list, "rate").map((x) => x.name),
    ["hgetall", "get", "set"],
  );
});

test("clients group by name with WeManageIt's own first", () => {
  const c = (id: string, name: string, weManageIt = false) => ({
    id,
    name,
    weManageIt,
    ageSeconds: 1,
    idleSeconds: 0,
    db: 0,
    command: "get",
    flags: "N",
    queryBuffer: 0,
    outputMemory: 0,
    totalMemory: 0,
    subscriptions: 0,
  });
  const groups = groupClients([
    c("1", ""),
    c("2", "app"),
    c("3", "wmi:public:core:a", true),
    c("4", "app"),
  ]);
  assert.deepEqual(
    groups.map((g) => [g.name, g.clients.length]),
    [
      ["wmi:public:core:a", 1],
      ["app", 2],
      ["No Client Name", 1],
    ],
  );
});

test("micros and kbps read in units people know", () => {
  assert.equal(micros(5), "5.0 µs");
  assert.equal(micros(25000), "25 ms");
  assert.equal(micros(null), "—");
  assert.equal(kbps(1), "1.0 KiB/s");
  assert.equal(kbps(undefined), "—");
});

test("database links round-trip", () => {
  assert.equal(databaseHash(""), "#Databases");
  const h = databaseHash(corePostgresID, "activity");
  assert.deepEqual(routeFromHash(h), { db: corePostgresID, tab: "activity" });
  assert.deepEqual(routeFromHash("#Alerts?db=x"), { db: "", tab: "" });
});

test("only the newest sample keeps Valkey's live detail", () => {
  const detail = {
    commands: [],
    clients: [],
    clientsTotal: 0,
    slowLog: { entries: [], length: 0 },
    latency: [],
    pubsub: { channels: 0, patterns: 0, top: [] },
    replicas: [],
  };
  const a = sample({ engine: "valkey", valkey: detail });
  const b = sample({ engine: "valkey", valkey: detail });
  const kept = remember([a], b);
  assert.equal(kept[0].valkey, undefined);
  assert.ok(kept[1].valkey);
});
