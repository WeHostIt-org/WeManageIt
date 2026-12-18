import { assert, test } from "../observe/lib/testing";
import {
  blockedName,
  oddName,
  forwardCommand,
  joinPath,
  parentPath,
  service,
} from "./api";
import { controlsText, emptyPolicy, policyProblems } from "./access-api";
import { teleportLink } from "./recordings-api";

test("service sessions by protocol", () => {
  assert.equal(service("sftp"), "files");
  assert.equal(service("tcp"), "forward");
  assert.equal(service("ssh"), "");
  assert.equal(service("rdp"), "");
});

test("file names and paths", () => {
  assert.equal(blockedName("setup.EXE", ["exe"]), true);
  assert.equal(blockedName("notes.txt", ["exe"]), false);
  assert.equal(blockedName("evil.exe. ", ["exe"]), true);
  assert.equal(blockedName("/d/evil.EXE::$DATA", ["exe"]), true);
  assert.equal(blockedName("x.tar.gz", ["tar.gz"]), true);
  assert.equal(blockedName("a.exe.txt", ["exe"]), false);
  assert.equal(oddName("a.txt."), true);
  assert.equal(oddName("a:b"), true);
  assert.equal(oddName("/dir.v2/a.txt"), false);
  assert.equal(blockedName("Makefile", ["exe"]), false);
  assert.equal(parentPath("/home/ops/logs"), "/home/ops");
  assert.equal(parentPath("/home"), "/");
  assert.equal(parentPath("/"), "/");
  assert.equal(joinPath("/home/ops", "a.txt"), "/home/ops/a.txt");
  assert.equal(joinPath("/", "a.txt"), "/a.txt");
});

test("the forward command listens on loopback only", () => {
  assert.equal(
    forwardCommand({ name: "orders-db", port: 5432 }),
    "wmi remote forward orders-db --listen 127.0.0.1:5432",
  );
  // Privileged ports move up; names with spaces are quoted.
  assert.equal(
    forwardCommand({ name: "Orders DB", port: 22 }),
    'wmi remote forward "Orders DB" --listen 127.0.0.1:10022',
  );
});

test("Teleport links must be https", () => {
  assert.equal(
    teleportLink("https://teleport.example.com/web/x"),
    "https://teleport.example.com/web/x",
  );
  assert.equal(teleportLink("javascript:alert(1)"), "");
  assert.equal(teleportLink("http://teleport.example.com/x"), "");
});

test("RA5 policy controls and checks", () => {
  const p = {
    ...emptyPolicy(),
    name: "Guard Rails",
    principals: ["user:u1"],
    sharedTyping: true,
    commands: [{ pattern: "^rm", action: "deny" as const }],
    scanFiles: true,
    changeFreezes: true,
  };
  const text = controlsText(p);
  for (const want of [
    "Shared Typing",
    "1 Command Rule",
    "Scan Files",
    "Closed In Freezes",
  ])
    assert.ok(text.includes(want), want);
  assert.deepEqual(policyProblems(p), []);
  assert.ok(
    policyProblems({ ...p, commands: [{ pattern: " ", action: "deny" }] })
      .length > 0,
  );
});
