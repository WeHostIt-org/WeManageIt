import { assert, test } from "../../observe/lib/testing";
import {
  bytes,
  confirmFor,
  emptyInput,
  inputProblem,
  migrationNote,
  pluginNote,
  rows,
  stateTone,
  text,
  type PBSMigration,
} from "./model";

test("inputProblem checks a backup server before saving", () => {
  const ok = {
    ...emptyInput(),
    name: "backup-1",
    url: "https://pbs.example.org:8007",
    tokenId: "wemanageit@pbs!ops",
    tokenSecret: "s",
  };
  assert.equal(inputProblem(ok, true), "");
  assert.match(
    inputProblem({ ...ok, url: "http://pbs.example.org" }, true),
    /HTTPS/,
  );
  assert.match(
    inputProblem({ ...ok, url: ok.url + "/api2/json" }, true),
    /without a path/,
  );
  assert.match(
    inputProblem({ ...ok, tokenId: "ops" }, true),
    /user@realm!name/,
  );
  assert.match(inputProblem({ ...ok, tokenSecret: "" }, true), /secret/);
  assert.equal(inputProblem({ ...ok, tokenSecret: "" }, false), "");
  assert.match(inputProblem({ ...ok, fingerprint: "zz" }, true), /fingerprint/);
  assert.equal(
    inputProblem({ ...ok, fingerprint: "AB:".repeat(31) + "AB" }, true),
    "",
  );
});

test("confirmFor asks to type what a destructive change removes", () => {
  const forget = {
    name: "forgetSnapshot",
    label: "Forget",
    write: true,
    confirm: "snapshot",
  };
  assert.equal(
    confirmFor(forget, { snapshot: "vm/100/2026-10-11T02:00:00Z" }),
    "vm/100/2026-10-11T02:00:00Z",
  );
  const prune = {
    name: "pruneGroup",
    label: "Prune",
    write: true,
    confirm: "group",
    dryRun: "dryRun",
  };
  assert.equal(confirmFor(prune, { group: "vm/100" }), "");
  assert.equal(confirmFor(prune, { group: "vm/100", dryRun: true }), "");
  assert.equal(confirmFor(prune, { group: "vm/100", dryRun: false }), "vm/100");
  assert.equal(
    confirmFor({ name: "datastores", label: "Datastores", write: false }, {}),
    "",
  );
  assert.equal(confirmFor(undefined, {}), "");
});

test("confirmFor names the datastore, the namespace and the console call", () => {
  const forget = {
    name: "forgetSnapshot",
    label: "Forget",
    write: true,
    confirm: "snapshot",
  };
  assert.equal(
    confirmFor(forget, { snapshot: "vm/100/x", store: "store1" }),
    "vm/100/x in store1",
  );
  assert.equal(
    confirmFor(forget, { snapshot: "vm/100/x", store: "store1", ns: "a/b" }),
    "vm/100/x in store1/a/b",
  );
  const prune = {
    name: "pruneDatastore",
    label: "Prune",
    write: true,
    confirm: "store",
    dryRun: "dryRun",
  };
  assert.equal(
    confirmFor(prune, { store: "store1", ns: "team", dryRun: false }),
    "store1/team",
  );
  const ns = {
    name: "deleteNamespace",
    label: "Delete",
    write: true,
    confirm: "ns",
  };
  assert.equal(confirmFor(ns, { store: "store1", ns: "team" }), "store1/team");
  const console = { name: "apiConsole", label: "API", write: true };
  assert.equal(confirmFor(console, { method: "get", path: "/version" }), "");
  assert.equal(
    confirmFor(console, { method: "delete", path: "/api2/json/admin/gc" }),
    "DELETE /admin/gc",
  );
});

test("values from the backup server are shown as text", () => {
  assert.equal(bytes(0), "0 B");
  assert.equal(bytes(1536), "1.5 KiB");
  assert.equal(bytes(3 * 1024 ** 4), "3.0 TiB");
  assert.equal(bytes(null), "—");
  assert.equal(text(["a", "b"]), "a, b");
  assert.equal(text(true), "Yes");
  assert.equal(text("<b>x</b>"), "<b>x</b>");
  assert.equal(text({ a: 1 }), '{"a":1}');
  assert.deepEqual(rows({ message: "x" }), []);
  assert.equal(stateTone("failed"), "bad");
  assert.equal(stateTone("warnings"), "warn");
  assert.equal(stateTone("ok"), "good");
  assert.equal(stateTone(undefined), "unknown");
});

test("the carry-over says what waits and when the plugin can go", () => {
  const m: PBSMigration = {
    pluginInstalled: true,
    pluginConnections: 2,
    legacyServers: 1,
    waiting: 3,
    servers: 0,
    fromPlugin: 0,
    fromCore: 0,
  };
  assert.match(
    migrationNote(m),
    /^3 backup servers wait to be carried over from the Proxmox Backup Server plugin's connections and servers saved before the plugin/,
  );
  assert.equal(pluginNote(m), "");
  const done = { ...m, waiting: 0, servers: 3 };
  assert.equal(migrationNote(done), "");
  assert.match(pluginNote(done), /Remove the plugin/);
  assert.equal(pluginNote({ ...done, pluginInstalled: false }), "");
});
