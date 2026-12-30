import { assert, test } from "../observe/lib/testing";
import {
  bytes,
  configChanges,
  configProblems,
  itemName,
  pathProblem,
  serverState,
  splitLines,
  type FIMConfig,
  type FIMServer,
} from "./model";

const config: FIMConfig = {
  environmentId: "e1",
  enabled: false,
  paths: ["/etc"],
  exclude: [],
  sensors: true,
  diffs: false,
  everyMinutes: 60,
  maxFiles: 20000,
  maxMB: 512,
  maxFileMB: 64,
  cpuPercent: 20,
  version: 1,
};

test("pathProblem accepts the allowed roots and paths below them", () => {
  for (const p of [
    "/etc",
    "/etc/ssh",
    "/home/alice/.ssh",
    "/home/*/.ssh",
    "/var/spool/cron/crontabs",
  ])
    assert.equal(pathProblem(p), "", p);
  for (const p of [
    "/var/lib/docker",
    "etc",
    "/etc/../root",
    "/etc//x",
    "/home/a b/.ssh",
    "/",
  ])
    assert.ok(pathProblem(p) !== "", p);
});

test("configProblems checks ranges and every path", () => {
  assert.deepEqual(configProblems(config), []);
  assert.equal(configProblems({ ...config, paths: [] }).length, 1);
  assert.equal(
    configProblems({ ...config, cpuPercent: 90, everyMinutes: 1 }).length,
    2,
  );
  assert.equal(configProblems({ ...config, exclude: ["a b"] }).length, 1);
});

test("configChanges says what saving does, including a new baseline", () => {
  assert.deepEqual(configChanges(config, config), []);
  const on = { ...config, enabled: true };
  assert.equal(configChanges(config, on).length, 1);
  const moved = configChanges(on, { ...on, paths: ["/etc", "/opt"] });
  assert.ok(moved.includes("Watches /etc, /opt"));
  assert.ok(moved.includes("The next scan takes a new baseline"));
});

test("serverState never relies on colour alone", () => {
  const s: FIMServer = {
    environmentId: "e1",
    name: "web-1",
    eligible: true,
    enabled: true,
    sensors: true,
    diffs: false,
    everyMinutes: 60,
    state: "ok",
    message: "",
    checkedAt: null,
    baselineAt: null,
    tookMs: 0,
    files: 0,
    hashedBytes: 0,
    complete: true,
    stopped: "",
    dropped: 0,
    refused: [],
    changes24h: 0,
    scanning: false,
  };
  assert.equal(serverState(s).text, "Watching");
  assert.equal(serverState({ ...s, complete: false }).text, "Partial scan");
  assert.equal(
    serverState({ ...s, state: "old_agent" }).text,
    "Agent needs an upgrade",
  );
  assert.equal(
    serverState({ ...s, eligible: false }).text,
    "Needs host management",
  );
  assert.equal(serverState({ ...s, enabled: false }).text, "Off");
});

test("itemName, bytes and splitLines", () => {
  assert.equal(itemName("user:alice", "user"), "User alice");
  assert.equal(itemName("/etc/hosts", "file"), "/etc/hosts");
  assert.equal(bytes(512), "512 B");
  assert.equal(bytes(1536), "1.5 KB");
  assert.deepEqual(splitLines(" /etc\n/opt, /etc\n\n"), ["/etc", "/opt"]);
});
