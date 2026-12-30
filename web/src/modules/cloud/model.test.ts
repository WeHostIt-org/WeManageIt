import { assert, test } from "../observe/lib/testing";
import {
  cancellable,
  changeBlock,
  destroyBlock,
  opVerbs,
  HOST_NAME,
  opStateLabels,
  opStateTone,
  type Connection,
  type Operation,
  filterServers,
  firstPage,
  kindLabels,
  kindTone,
  memory,
  money,
  noFilters,
  PHONE_ROWS,
  railsSet,
  statusLabel,
  totals,
  type CloudServer,
  emptyPool,
  eventLabels,
  eventTone,
  modeHelp,
  modeLabels,
  modeTone,
  poolProblem,
  poolStatus,
  type Pool,
  type PoolMode,
  type ScaleEvent,
} from "./model";

const server = (over: Partial<CloudServer>): CloudServer => ({
  id: "1",
  providerId: "p1",
  provider: "hetzner",
  connection: "Main",
  externalId: "1001",
  name: "web-1",
  origin: "found",
  kind: "unmanaged",
  ownership: "untagged",
  state: "present",
  status: "running",
  type: "cx22",
  location: "nbg1",
  image: "ubuntu-24.04",
  vcpus: 2,
  memoryMb: 4096,
  diskGb: 40,
  monthly: "3.79",
  currency: "EUR",
  ipv4: "203.0.113.5",
  ipv6: "",
  tags: {},
  providerProtected: false,
  protected: false,
  volumes: 0,
  environmentId: "",
  environmentName: "",
  poolId: "",
  poolName: "",
  bound: "",
  drainAt: null,
  providerCreated: null,
  seenAt: null,
  goneAt: null,
  createdBy: "",
  createdAt: "2026-12-01T10:00:00Z",
  version: 1,
  role: "",
  customer: "",
  game: "",
  expiresAt: null,
  snapshotHours: 0,
  snapshotKeep: 7,
  snapshotNext: null,
  rescue: false,
  setup: "",
  setupEvent: "",
  setupRun: "",
  setupMessage: "",
  flowId: "",
  revenue: "0.00",
  ...over,
});

test("every kind has words, and unknown is never shown as good", () => {
  assert.equal(kindLabels.agent, "Agent Only");
  assert.equal(kindTone("managed"), "good");
  assert.equal(kindTone("unknown"), "warn");
  assert.equal(statusLabel("weird"), "Unknown");
});

test("filters match name, address and linked Server", () => {
  const list = [
    server({}),
    server({ id: "2", name: "db", kind: "managed", ipv4: "198.51.100.9" }),
    server({ id: "3", name: "x", environmentName: "billing-api" }),
  ];
  assert.equal(
    filterServers(list, { ...noFilters, search: "198.51" }).length,
    1,
  );
  assert.equal(
    filterServers(list, { ...noFilters, kind: "managed" }).length,
    1,
  );
  assert.equal(
    filterServers(list, { ...noFilters, search: "billing" }).length,
    1,
  );
  assert.equal(
    filterServers(list, { ...noFilters, connection: "p2" }).length,
    0,
  );
});

test("money never shows an unknown amount as zero", () => {
  assert.equal(money("0.00", "EUR"), "Unknown");
  assert.equal(money("3.79", "EUR"), "3.79 EUR");
  assert.equal(totals({ USD: "6.00", EUR: "11.37" }), "11.37 EUR, 6.00 USD");
  assert.equal(totals({}), "None");
  assert.equal(memory(4096), "4 GB");
  assert.equal(memory(512), "512 MB");
});

test("changes need every rail", () => {
  const rails = {
    maxServers: 2,
    maxVcpus: 4,
    maxMemoryGb: 8,
    maxMonthly: "20",
  };
  assert.ok(railsSet(rails));
  assert.ok(!railsSet({ ...rails, maxMonthly: "0" }));
  assert.ok(!railsSet({ ...rails, maxServers: 0 }));
});

test("phones see a first page until Show All", () => {
  const rows = Array.from({ length: 50 }, (_, i) => i);
  assert.equal(firstPage(rows, true, false).length, PHONE_ROWS);
  assert.equal(firstPage(rows, true, true).length, 50);
  assert.equal(firstPage(rows, false, false).length, 50);
});

test("destroyBlock allows only an unprotected managed server", () => {
  const conn = { destroy: true } as Connection;
  const ok = server({ kind: "managed", state: "enrolled", origin: "created" });
  assert.equal(destroyBlock(ok, conn, false), "");
  assert.ok(destroyBlock(server({ state: "present" }), conn, false));
  assert.ok(destroyBlock({ ...ok, protected: true }, conn, false));
  assert.ok(destroyBlock({ ...ok, providerProtected: true }, conn, false));
  assert.ok(destroyBlock({ ...ok, volumes: 1 }, conn, false));
  assert.ok(destroyBlock(ok, { destroy: false } as Connection, false));
  assert.ok(destroyBlock(ok, undefined, false));
  assert.ok(destroyBlock(ok, conn, true));
  assert.ok(destroyBlock({ ...ok, state: "destroying" }, conn, false));
});

test("operation states have labels and are not told by colour alone", () => {
  for (const s of Object.keys(opStateLabels) as Operation["state"][]) {
    assert.ok(opStateLabels[s].length > 0);
    assert.ok(opStateTone(s));
  }
  const op = { state: "queued" } as Operation;
  assert.ok(cancellable(op));
  assert.ok(!cancellable({ ...op, state: "sending" }));
  assert.ok(!cancellable({ ...op, state: "done" }));
});

test("host names follow the DNS label rule", () => {
  for (const ok of ["web-1", "a", "app2"]) assert.ok(HOST_NAME.test(ok), ok);
  for (const bad of ["Web-1", "-web", "web-", "web_1", "web.1", ""])
    assert.ok(!HOST_NAME.test(bad), bad);
});

test("pool states and decisions are named, not told by colour alone", () => {
  const p = {
    state: "ok",
    mode: "act",
    draining: 0,
    pending: 0,
  } as Pool;
  assert.equal(poolStatus(p).label, "Watching");
  assert.equal(poolStatus({ ...p, mode: "off" }).label, "Off");
  assert.equal(poolStatus({ ...p, pending: 1 }).label, "Waiting for Servers");
  assert.equal(poolStatus({ ...p, draining: 1 }).label, "Draining");
  assert.equal(poolStatus({ ...p, state: "stopped" }).tone, "bad");
  for (const m of Object.keys(modeLabels) as PoolMode[])
    assert.ok(modeLabels[m] && modeHelp[m] && modeTone(m));
  for (const a of Object.keys(eventLabels) as ScaleEvent["action"][])
    assert.ok(eventLabels[a] && eventTone(a));
});

test("pool fields are checked as Core checks them", () => {
  const ok = {
    ...emptyPool("c1"),
    name: "game-eu",
    type: "cx22",
    location: "nbg1",
    image: "u",
  };
  assert.equal(poolProblem(ok), "");
  assert.ok(poolProblem({ ...ok, name: "Game EU" }));
  assert.ok(poolProblem({ ...ok, name: "a".repeat(33) }));
  assert.ok(poolProblem({ ...ok, type: "" }));
  assert.ok(poolProblem({ ...ok, minSize: 3, maxSize: 2 }));
  assert.ok(poolProblem({ ...ok, maxSize: 0 }));
  assert.ok(poolProblem({ ...ok, outAbove: 60, inBelow: 50 }));
  assert.equal(emptyPool("c1").mode, "off");
  assert.equal(emptyPool("c1").scaleIn, false);
});

test("changeBlock follows the server's power state and pool", () => {
  const conn = { actions: true } as Connection;
  const on = server({
    kind: "managed",
    state: "enrolled",
    origin: "created",
    status: "running",
    poolId: "",
  });
  const off = { ...on, status: "off" };
  assert.equal(changeBlock(on, conn, false, "stop"), "");
  assert.ok(changeBlock(on, conn, false, "start"));
  assert.ok(changeBlock(on, conn, false, "resize"));
  assert.equal(changeBlock(off, conn, false, "start"), "");
  assert.equal(changeBlock(off, conn, false, "resize"), "");
  assert.ok(changeBlock(off, conn, false, "stop"));
  assert.ok(changeBlock({ ...on, poolId: "p" }, conn, false, "stop"));
  assert.ok(changeBlock({ ...on, kind: "agent" }, conn, false, "stop"));
  assert.ok(changeBlock(on, { actions: false } as Connection, false, "stop"));
  assert.ok(changeBlock(on, conn, true, "stop"));
  assert.equal(opVerbs.resize[1], "Resizing");
});

test("the IaC filter splits servers by whether IaC manages them", () => {
  const list = [
    server({}),
    server({
      id: "2",
      managedBy: {
        projectId: "p1",
        project: "network",
        environmentId: "e1",
        environment: "staging",
        address: "hcloud_server.web",
      },
    }),
  ];
  assert.equal(filterServers(list, { ...noFilters, iac: "managed" }).length, 1);
  assert.equal(
    filterServers(list, { ...noFilters, iac: "unmanaged" }).length,
    1,
  );
  assert.equal(filterServers(list, noFilters).length, 2);
});

test("an IaC pool needs its environment and a variable name", () => {
  const ok = {
    ...emptyPool("c1"),
    name: "web",
    type: "cx22",
    location: "fsn1",
    image: "debian-12",
    backend: "iac" as const,
    iacEnvironmentId: "e1",
    iacVariable: "server_count",
  };
  assert.equal(poolProblem(ok), "");
  assert.ok(poolProblem({ ...ok, iacEnvironmentId: "" }));
  assert.ok(poolProblem({ ...ok, iacVariable: "" }));
  assert.ok(poolProblem({ ...ok, iacVariable: "1count" }));
  assert.ok(poolProblem({ ...ok, iacVariable: "a-b" }));
});
