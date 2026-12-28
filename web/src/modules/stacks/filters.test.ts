import { assert, test } from "../observe/lib/testing";
import type { Stack } from "../../lib/api";
import {
  active,
  breakable,
  chips,
  cleared,
  format,
  grouped,
  matches,
  none,
  options,
  parse,
  sorted,
  type Filters,
  type Row,
} from "./filters";

const now = Date.parse("2026-10-28T12:00:00Z");
const daysAgo = (d: number) => new Date(now - d * 86_400_000).toISOString();

function row(
  name: string,
  over: Partial<Row> = {},
  stack: Partial<Stack> = {},
): Row {
  return {
    stack: {
      id: name,
      environmentId: "e",
      name,
      definition: "",
      updated: "",
      version: 1,
      configuration: {
        source: "editor",
        files: [],
        hostFiles: [],
        envFile: "",
        bindings: {},
        arguments: {},
        ignoredServices: [],
      },
      services: [{ name: "web", image: "nginx:alpine" }],
      webhookSecret: false,
      ...stack,
    },
    server: "staff01",
    repository: "",
    tags: [],
    autoUpdate: false,
    updates: false,
    ...over,
  };
}
const git = (branch: string, commit = "a", latest = "a"): Partial<Stack> => ({
  configuration: {
    source: "git",
    files: [],
    hostFiles: [],
    envFile: "",
    bindings: {},
    arguments: {},
    ignoredServices: [],
    git: {
      repositoryId: "r",
      branch,
      commit: "",
      runDirectory: "vaultwarden",
      filePaths: ["vaultwarden/compose.yaml"],
      reclone: false,
    },
    webhook: { enabled: true, auth: "", forceDeploy: false },
  },
  gitCommit: commit,
  gitLatest: latest,
});
const f = (over: Partial<Filters>): Filters => ({ ...none, ...over });
const names = (rows: Row[]) => rows.map((r) => r.stack.name);

const vault = row(
  "staff01_vaultwarden",
  {
    repository: "docker-compose_files",
    tags: ["prod"],
    autoUpdate: true,
    status: {
      id: "v",
      state: "running",
      health: "healthy",
      running: 1,
      containers: 1,
      lastDeploy: { state: "succeeded", finished: daysAgo(2) },
    },
  },
  {
    ...git("main", "a", "b"),
    services: [{ name: "vaultwarden", image: "vaultwarden/server:1.32" }],
  },
);
const crowdsec = row(
  "netsec01_crowdsec_manager",
  {
    server: "netsec01",
    updates: true,
    status: {
      id: "c",
      state: "partial",
      health: "unhealthy",
      running: 1,
      containers: 2,
      lastDeploy: { state: "failed", finished: daysAgo(10) },
    },
  },
  {
    configuration: {
      source: "host",
      files: [],
      hostFiles: ["/opt/crowdsec/compose.yaml"],
      envFile: "",
      bindings: {},
      arguments: {},
      ignoredServices: [],
    },
    services: [
      { name: "a", image: "x" },
      { name: "b", image: "y" },
      { name: "c", image: "z" },
    ],
  },
);
const plain = row("mon01_grafana", {
  server: "mon01",
  status: {
    id: "g",
    state: "stopped",
    health: "unknown",
    running: 0,
    containers: 0,
  },
});
const rows = [vault, crowdsec, plain];

test("the search reads names, Servers, services, images and repository paths", () => {
  const find = (text: string) =>
    names(rows.filter((r) => matches(r, f({ text }), now)));
  assert.deepEqual(find("grafana"), ["mon01_grafana"]);
  assert.deepEqual(find("NETSEC01"), ["netsec01_crowdsec_manager"]);
  assert.deepEqual(find("vaultwarden/server"), ["staff01_vaultwarden"]);
  assert.deepEqual(find("vaultwarden/compose"), ["staff01_vaultwarden"]);
  assert.deepEqual(find("docker-compose_files"), ["staff01_vaultwarden"]);
  assert.deepEqual(find("/opt/crowdsec"), ["netsec01_crowdsec_manager"]);
  assert.deepEqual(find("nginx"), ["mon01_grafana"]);
  assert.deepEqual(find("  "), names(rows));
});

test("each filter narrows the list, and filters combine", () => {
  const pick = (over: Partial<Filters>) =>
    names(rows.filter((r) => matches(r, f(over), now)));
  assert.deepEqual(pick({ servers: ["staff01", "mon01"] }), [
    "staff01_vaultwarden",
    "mon01_grafana",
  ]);
  assert.deepEqual(pick({ states: ["partial", "stopped"] }), [
    "netsec01_crowdsec_manager",
    "mon01_grafana",
  ]);
  assert.deepEqual(pick({ sources: ["git"] }), ["staff01_vaultwarden"]);
  assert.deepEqual(pick({ sources: ["editor"] }), ["mon01_grafana"]);
  assert.deepEqual(
    pick({ repository: "docker-compose_files", branch: "main" }),
    ["staff01_vaultwarden"],
  );
  assert.deepEqual(pick({ branch: "dev" }), []);
  assert.deepEqual(pick({ behind: true }), ["staff01_vaultwarden"]);
  assert.deepEqual(pick({ drifted: true }), []);
  assert.deepEqual(pick({ auto: "on" }), ["staff01_vaultwarden"]);
  assert.deepEqual(pick({ auto: "off" }), [
    "netsec01_crowdsec_manager",
    "mon01_grafana",
  ]);
  assert.deepEqual(pick({ updates: true }), ["netsec01_crowdsec_manager"]);
  assert.deepEqual(pick({ webhook: true }), ["staff01_vaultwarden"]);
  assert.deepEqual(pick({ tags: ["prod"] }), ["staff01_vaultwarden"]);
  assert.deepEqual(pick({ deploy: "failed" }), ["netsec01_crowdsec_manager"]);
  assert.deepEqual(pick({ deploy: "never" }), ["mon01_grafana"]);
  assert.deepEqual(pick({ within: 7 }), ["staff01_vaultwarden"]);
  assert.deepEqual(pick({ within: 30, servers: ["netsec01"] }), [
    "netsec01_crowdsec_manager",
  ]);
  assert.deepEqual(pick({ servers: ["staff01"], states: ["stopped"] }), []);
});

test("a Stack whose status has not arrived counts as unknown", () => {
  const waiting = row("waiting");
  assert.ok(matches(waiting, f({ states: ["unknown"] }), now));
  assert.ok(!matches(waiting, f({ states: ["running"] }), now));
  assert.ok(matches(waiting, f({ deploy: "never" }), now));
});

test("the address round-trips and drops unknown values", () => {
  const all: Filters = {
    text: "vault warden",
    servers: ["staff01", "net sec,01"],
    states: ["partial"],
    sources: ["git", "host"],
    repository: "docker-compose_files",
    branch: "main",
    behind: true,
    drifted: true,
    auto: "off",
    updates: true,
    webhook: true,
    starred: true,
    tags: ["prod"],
    deploy: "failed",
    within: 7,
    sort: "deployed",
    group: true,
  };
  assert.deepEqual(parse(format(all)), all);
  assert.equal(format(none), "");
  assert.deepEqual(parse(""), none);
  assert.deepEqual(
    parse(
      "status=broken&status=running&source=ftp&auto=maybe&within=3&sort=size&deploy=x&server=a&server=a",
    ),
    { ...none, states: ["running"], servers: ["a"] },
  );
});

test("sorting puts problems, the newest deploy and the largest Stack first", () => {
  assert.deepEqual(names(sorted(rows, "name")), [
    "mon01_grafana",
    "netsec01_crowdsec_manager",
    "staff01_vaultwarden",
  ]);
  assert.deepEqual(names(sorted(rows, "server")), [
    "mon01_grafana",
    "netsec01_crowdsec_manager",
    "staff01_vaultwarden",
  ]);
  assert.deepEqual(names(sorted(rows, "status")), [
    "netsec01_crowdsec_manager",
    "mon01_grafana",
    "staff01_vaultwarden",
  ]);
  assert.deepEqual(names(sorted(rows, "deployed")), [
    "staff01_vaultwarden",
    "netsec01_crowdsec_manager",
    "mon01_grafana",
  ]);
  assert.deepEqual(names(sorted(rows, "services")), [
    "netsec01_crowdsec_manager",
    "mon01_grafana",
    "staff01_vaultwarden",
  ]);
  // Ties fall back to the name, numbers in order.
  assert.deepEqual(names(sorted([row("app10"), row("app9")], "server")), [
    "app9",
    "app10",
  ]);
});

test("grouping by Server keeps each group's order and puts hidden Servers last", () => {
  const hidden = row("hidden", { server: "" });
  const groups = grouped(
    sorted([...rows, hidden, row("staff01_alpha")], "name"),
  );
  assert.deepEqual(
    groups.map((g) => [g.server, names(g.rows)]),
    [
      ["mon01", ["mon01_grafana"]],
      ["netsec01", ["netsec01_crowdsec_manager"]],
      ["staff01", ["staff01_alpha", "staff01_vaultwarden"]],
      ["", ["hidden"]],
    ],
  );
});

test("counts, chips and clearing", () => {
  const on = f({
    text: "x",
    servers: ["a", "b"],
    behind: true,
    within: 1,
    sort: "status",
    group: true,
  });
  assert.equal(active(on), 4);
  assert.deepEqual(
    chips(on).map((c) => c.label),
    ["Server: a", "Server: b", "Git Behind", "Deployed Within 1 Day"],
  );
  assert.deepEqual(chips(on)[0].without.servers, ["b"]);
  assert.deepEqual(cleared(on), { ...none, sort: "status", group: true });
  assert.deepEqual(
    options(rows, (r) => [r.server]),
    [
      { value: "mon01", count: 1 },
      { value: "netsec01", count: 1 },
      { value: "staff01", count: 1 },
    ],
  );
});

test("names break after separators only", () => {
  assert.deepEqual(breakable("can-mon-ovh_crowdsec.manager"), [
    "can-",
    "mon-",
    "ovh_",
    "crowdsec.",
    "manager",
  ]);
  assert.deepEqual(breakable("ghcr.io/acme/roundcube:latest"), [
    "ghcr.",
    "io/",
    "acme/",
    "roundcube:",
    "latest",
  ]);
  assert.deepEqual(breakable("plain"), ["plain"]);
});

test("Stacks whose running config differs from Git", () => {
  const drifted = row("drifted", { drift: 2 });
  assert.ok(matches(drifted, f({ drifted: true }), now));
  assert.ok(!matches(row("clean"), f({ drifted: true }), now));
  assert.deepEqual(
    chips(f({ drifted: true })).map((c) => c.label),
    ["Drifted From Git"],
  );
  assert.equal(format(f({ drifted: true })), "drifted=1");
  assert.equal(parse("drifted=1").drifted, true);
});
