import { assert, test } from "../observe/lib/testing";
import {
  configChange,
  costMonth,
  filterGuests,
  needsRestart,
  startLayers,
  taskLabel,
  taskTone,
  guestActions,
  noFilters,
  operationLabel,
  ruleSummary,
  scopeConfirm,
  scopeLabel,
  snapshotNameError,
  storageTone,
  tokenReason,
  type ConfigEntry,
  type Guest,
  guestCharts,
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

test("turns configuration edits into set and delete", () => {
  const entries: ConfigEntry[] = [
    { key: "cores", value: "2", editable: true },
    { key: "memory", value: "2048", pending: "4096", editable: true },
    { key: "cipassword", value: "set", editable: true, secret: true },
    { key: "description", value: "web", editable: true },
    { key: "digest", value: "x", editable: false },
  ];
  assert.deepEqual(
    configChange(entries, {
      cores: "4",
      memory: "4096",
      cipassword: "",
      description: " ",
      digest: "y",
      tags: "prod",
    }),
    { set: { cores: "4", tags: "prod" }, delete: ["description"] },
  );
  assert.deepEqual(configChange(entries, { cipassword: "new" }).set, {
    cipassword: "new",
  });
  assert.equal(needsRestart("cores", true), true);
  assert.equal(needsRestart("tags", true), false);
  assert.equal(needsRestart("cores", false), false);
});

test("lays out start dependencies and colours tasks", () => {
  const d = (vmid: number, ...on: number[]) => ({
    vmid,
    dependsOn: on.map((dependsOn) => ({ vmid, dependsOn, waitSeconds: 300 })),
  });
  assert.deepEqual(
    startLayers([d(100), d(101, 100), d(102, 101, 100), d(103, 999)]),
    [[100, 103], [101], [102]],
  );
  // A cycle does not loop.
  assert.equal(startLayers([d(1, 2), d(2, 1)]).flat().length, 2);
  assert.equal(taskTone({ status: "OK", running: false }), "good");
  assert.equal(taskTone({ status: "", running: true }), "warn");
  assert.equal(taskTone({ status: "command failed", running: false }), "bad");
  assert.equal(
    operationLabel({ action: "node-reboot", target: "", node: "pve1" }),
    "Planned reboot of pve1",
  );
});

test("firewall scopes and rules read plainly", () => {
  assert(scopeLabel("datacenter") === "Datacenter");
  assert(scopeLabel("node:pve1") === "Node pve1");
  assert(scopeLabel("group:web") === "Security Group web");
  assert(scopeConfirm("datacenter", "lab") === "lab");
  assert(scopeConfirm("guest:100", "lab") === "100");
  assert(
    ruleSummary({
      pos: 0,
      type: "in",
      action: "ACCEPT",
      proto: "tcp",
      dport: "22",
      source: "10.0.0.0/24",
      enable: true,
    }) === "IN ACCEPT tcp port 22 from 10.0.0.0/24",
  );
  assert(
    ruleSummary({
      pos: 1,
      type: "in",
      action: "ACCEPT",
      macro: "SSH",
      enable: true,
    }) === "IN ACCEPT SSH",
  );
});

test("guest metrics query one guest of one cluster", () => {
  const charts = guestCharts("c1", 101);
  assert.deepEqual(
    charts.map((c) => c.id),
    ["cpu", "memory", "network", "disk"],
  );
  for (const c of charts)
    for (const [, expr] of c.exprs)
      assert.ok(expr.endsWith('{cluster_id="c1",vmid="101"}'), expr);
});

test("a Proxmox task reads as its action", () => {
  assert.equal(taskLabel("qmstart"), "Start VM");
  assert.equal(taskLabel("vzdump"), "Back Up Guests");
  assert.equal(taskLabel("auth-realm-sync"), "Sync Realm");
  assert.equal(taskLabel("something-new"), "Other Task");
  assert.equal(taskLabel("constructor"), "Other Task");
});

test("the cost month field starts at the report's month", () => {
  assert.equal(costMonth("", undefined), "");
  assert.equal(costMonth("", { month: "2026-12" }), "2026-12");
  assert.equal(costMonth("2026-10", { month: "2026-12" }), "2026-10");
});
