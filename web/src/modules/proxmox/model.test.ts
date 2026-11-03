import { assert, test } from "../observe/lib/testing";
import {
  filterGuests,
  guestActions,
  noFilters,
  operationLabel,
  snapshotNameError,
  storageTone,
  tokenReason,
  type Guest,
} from "./model";

const guest = (over: Partial<Guest>): Guest => ({
  vmid: 100,
  name: "web",
  type: "qemu",
  node: "pve1",
  status: "running",
  template: false,
  cpu: 0,
  maxCpu: 2,
  mem: 0,
  maxMem: 0,
  disk: 0,
  maxDisk: 0,
  uptime: 0,
  tags: [],
  volumes: [],
  configOk: true,
  ...over,
});

const guests = [
  guest({ vmid: 100, name: "web", tags: ["prod"] }),
  guest({
    vmid: 101,
    name: "db",
    type: "lxc",
    node: "pve2",
    status: "stopped",
  }),
  guest({
    vmid: 9000,
    name: "debian-template",
    status: "stopped",
    template: true,
  }),
];

test("filters Guests by text, node, type, status and Server link", () => {
  const ids = (f: Partial<typeof noFilters>, servers = {}) =>
    filterGuests(guests, { ...noFilters, ...f }, servers).map((g) => g.vmid);
  assert.deepEqual(ids({}), [100, 101, 9000]);
  assert.deepEqual(ids({ search: "PROD" }), [100]);
  assert.deepEqual(ids({ search: "101" }), [101]);
  assert.deepEqual(ids({ node: "pve2" }), [101]);
  assert.deepEqual(ids({ type: "qemu" }), [100, 9000]);
  assert.deepEqual(ids({ status: "stopped" }), [101]);
  assert.deepEqual(ids({ status: "template" }), [9000]);
  const servers = { 101: { id: "e1", name: "db-01" } };
  assert.deepEqual(ids({ linked: true }, servers), [101]);
  assert.deepEqual(ids({ search: "db-01" }, servers), [101]);
});

test("offers the power changes that fit a Guest's state", () => {
  const actions = (g: Partial<Guest>, opts = {}) =>
    guestActions(guest(g), opts).map((a) => a.action);
  assert.deepEqual(actions({}), [
    "shutdown",
    "reboot",
    "migrate",
    "snapshot",
    "suspend",
    "stop",
    "reset",
  ]);
  assert.deepEqual(actions({ type: "lxc" }), [
    "shutdown",
    "reboot",
    "migrate",
    "snapshot",
    "stop",
  ]);
  assert.deepEqual(actions({ status: "stopped" }), [
    "start",
    "migrate",
    "snapshot",
  ]);
  assert.deepEqual(actions({}, { paused: true }), ["resume", "stop"]);
  assert.deepEqual(actions({ template: true }), []);
  const stop = guestActions(guest({})).find((a) => a.action === "stop")!;
  assert.equal(stop.danger, true);
  assert.equal(stop.label, "Stop");
});

test("disables actions while busy, without privileges or with one node", () => {
  const busy = guestActions(guest({}), { busy: "migrate" });
  assert.ok(busy.every((a) => a.disabled && a.reason === "Migrating…"));
  const caps = {
    power: { privilege: "VM.PowerMgmt", allowed: true, partial: false },
    migrate: { privilege: "VM.Migrate", allowed: false, partial: false },
    snapshot: { privilege: "VM.Snapshot", allowed: false, partial: true },
  };
  const byAction = Object.fromEntries(
    guestActions(guest({}), { capabilities: caps }).map((a) => [a.action, a]),
  );
  assert.equal(byAction.shutdown.disabled, false);
  assert.equal(byAction.migrate.reason, "The API token lacks VM.Migrate");
  assert.equal(byAction.snapshot.disabled, false);
  const single = guestActions(guest({}), { nodes: 1 }).find(
    (a) => a.action === "migrate",
  )!;
  assert.equal(single.reason, "The cluster has one node");
  assert.equal(tokenReason(null, "power"), "");
});

test("checks snapshot names and labels operations", () => {
  assert.equal(snapshotNameError("before-php84"), "");
  assert.notEqual(snapshotNameError("1bad"), "");
  assert.notEqual(snapshotNameError("current"), "");
  assert.notEqual(snapshotNameError("a"), "");
  assert.equal(
    operationLabel({ action: "migrate", target: "pve2" }),
    "Migrate to pve2",
  );
  assert.equal(operationLabel({ action: "shutdown", target: "" }), "Shut Down");
  assert.equal(
    operationLabel({ action: "rollback", target: "before" }),
    "Roll back to before",
  );
});

test("colours storage by how full it is", () => {
  assert.equal(storageTone(50, 100), "good");
  assert.equal(storageTone(85, 100), "warn");
  assert.equal(storageTone(96, 100), "bad");
  assert.equal(storageTone(0, 0), "neutral");
});
