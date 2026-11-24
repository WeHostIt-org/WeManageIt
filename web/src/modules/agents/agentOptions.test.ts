import { assert, test } from "../observe/lib/testing";
import {
  agentOptions,
  blockText,
  optionTags,
  parseBlock,
  withImplied,
} from "./agentOptions";

test("refusals from agents and Core name the options they need", () => {
  const cases: [string, string[], string][] = [
    [
      "Machine images are not enabled on this server. Restart the agent with -machine-backups (it reads every file on the server)",
      ["machine-backups"],
      "Machine Images are",
    ],
    [
      "Backups are not enabled on this server. Restart the agent with -backups",
      ["backups"],
      "Backups are",
    ],
    [
      "Hooks are not enabled on this server. Restart the agent with -backup-commands",
      ["backup-commands"],
      "Backup Commands are",
    ],
    [
      "Host access is not enabled on this server. Restart the agent with -host-root.",
      ["host-root"],
      "Host Management is",
    ],
    [
      "Package upgrades are not enabled on this server. Restart the agent with -host-root and -os-updates",
      ["host-root", "os-updates"],
      "OS Updates are",
    ],
    [
      "Host terminals are disabled on this server. Restart the agent with -terminal.",
      ["terminal"],
      "Host Terminal is",
    ],
    [
      "Host Scripts are not enabled on this server. Restart the agent with -host-scripts",
      ["host-scripts"],
      "Host Scripts are",
    ],
    [
      "Image builds are not enabled on this server. Restart the agent with -builds",
      ["builds"],
      "Image Builds are",
    ],
    [
      "This server's agent predates image builds. Upgrade the agent and start it with -builds",
      ["builds"],
      "Image Builds are",
    ],
    [
      "This agent does not run uptime checks; restart it with -uptime",
      ["uptime"],
      "Uptime Checks are",
    ],
    [
      "Only agents with -uptime can check ping monitors",
      ["uptime"],
      "Uptime Checks are",
    ],
    [
      "This server's agent was not started with -file-connector for this protocol",
      ["file-connector"],
      "LAN File Sharing is",
    ],
    [
      "Package installs need the WeManageIt agent with -host-root and -os-updates",
      ["host-root", "os-updates"],
      "OS Updates are",
    ],
  ];
  for (const [text, options, title] of cases) {
    const b = parseBlock(text);
    assert.ok(b, text);
    assert.deepEqual(b!.options, options, text);
    assert.equal(b!.title, title, text);
  }
});

test("other errors are not blocks", () => {
  for (const text of [
    "",
    "Server not found",
    "Checkouts are not enabled on this server. Restart the agent with -checkouts set to a directory",
    "The agent found no operating system or package database files under its -host-root",
  ])
    assert.equal(parseBlock(text), null, text);
});

test("the explanation names the server", () => {
  const b = parseBlock("Restart the agent with -machine-backups")!;
  assert.equal(
    blockText(b, "web-01"),
    "Machine Images are not enabled on web-01. This is switched on from the server, not from WeManageIt.",
  );
  assert.ok(blockText(b).includes("on this Server."));
});

test("ticking an option ticks what it needs", () => {
  assert.deepEqual([...withImplied(["machine-backups", "os-updates"])].sort(), [
    "backups",
    "host-root",
    "machine-backups",
    "os-updates",
  ]);
});

test("tags show the change and the risk", () => {
  const o = (id: string) => agentOptions.find((x) => x.id === id)!;
  const current = new Set(["backups", "docker-restricted"]);
  const labels = (
    id: string,
    ticked: boolean,
    c = current as Set<string> | null,
    method = "systemd",
  ) => optionTags(o(id), ticked, c, { method }).map((t) => t.label);
  assert.deepEqual(labels("backups", true), ["On Now"]);
  assert.deepEqual(labels("backups", false), ["Will Turn Off"]);
  assert.deepEqual(labels("terminal", true), ["Will Turn On", "Root Access"]);
  assert.deepEqual(labels("terminal", false), ["Root Access"]);
  assert.deepEqual(labels("docker-restricted", false), [
    "Will Turn Off",
    "Root Access",
  ]);
  assert.deepEqual(labels("machine-backups", true, null), [
    "Unknown",
    "Reads Every File",
  ]);
  assert.deepEqual(labels("terminal", true, current, "docker"), [
    "Needs the System Service",
  ]);
  assert.deepEqual(labels("host-scripts", true), [
    "Will Turn On",
    "Root Access",
  ]);
  for (const method of ["docker", "kubernetes"])
    assert.deepEqual(labels("host-scripts", true, current, method), [
      "Needs the System Service",
    ]);
  assert.equal(o("host-scripts").install, "hostScripts");
  assert.deepEqual(
    optionTags(o("backups"), false, null, { onboarding: true }).map(
      (t) => t.label,
    ),
    ["Suggested"],
  );
});
