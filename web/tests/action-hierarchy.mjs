// Action hierarchy and sticky target context in a real browser, no Core
// needed: bundles the pages, mocks the API, and checks that destructive
// actions are apart from routine ones and named after their target, that
// focus comes back from a dialog, and that the target stays in view on a
// scrolled page, all with a 120-character name.
//
//   node tests/action-hierarchy.mjs
//
// WMI_TEST_OUT chooses where the bundle goes; WMI_TEST_SHOTS, when set, is a
// folder for screenshots.
import { chromium } from "@playwright/test";
import { build } from "esbuild";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dir = path.join(
  process.env.WMI_TEST_OUT || os.tmpdir(),
  "wmi-action-hierarchy",
);
fs.mkdirSync(dir, { recursive: true });
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const entry = path.join(dir, "page.tsx");
const src = (p) => JSON.stringify(path.join(web, "src", p).replace(/\\/g, "/"));
fs.writeFileSync(
  entry,
  `
import { createRoot } from "react-dom/client";
import { useState } from "react";
import { ConfirmHost } from ${src("components/ConfirmDialog")};
import { setCacheScope } from ${src("lib/pagecache")};
import Git from ${src("modules/git/GitIntegration")};
import Containers from ${src("modules/containers/Containers")};
import Hosts from ${src("modules/hosts/Hosts")};
import Repositories from ${src("modules/backups/Repositories")};
import { GuestPage } from ${src("modules/proxmox/GuestPage")};
setCacheScope("u1:admin");
const user = { id: "u1", username: "ada", role: "admin" };
const server = { id: "s1", name: "edge", endpoint: "agent://s1", tags: [], kind: "docker" };
const no = () => {};
const pages = {
  git: () => <Git environments={[server]} />,
  containers: () => { const [q, setQ] = useState(""); return <Containers environments={[server]} selected="s1" onSelect={no} user={user} settings={{ allowContainerRemoval: true }} onTerminal={no} search={q} onSearch={setQ} />; },
  hosts: () => <Hosts environments={[server]} selected="s1" onSelect={no} admin />,
  backups: () => <Repositories environments={[server]} />,
  guest: () => <div className="workspace-page"><GuestPage cluster="c1" vmid={101} overview={{ status: { nodes: [{ name: "node-a" }], capabilities: null }, busy: {}, servers: {} }} nodes={2} crumbs={[{ label: "Proxmox" }, { label: "Lab" }]} onBack={no} /></div>,
};
const Page = pages[new URLSearchParams(location.search).get("page")];
createRoot(document.getElementById("root")).render(
  <div className="app-shell"><div className="main-shell" style={{ marginLeft: 0 }}>
    <main id="main-content"><Page /></main>
  </div><ConfirmHost /></div>
);
`,
);
await build({
  entryPoints: [entry],
  bundle: true,
  outfile: path.join(dir, "page.js"),
  jsx: "automatic",
  nodePaths: [path.join(web, "node_modules")],
  define: { "process.env.NODE_ENV": '"production"' },
  loader: {
    ".css": "css",
    ".woff2": "empty",
    ".woff": "empty",
    ".ttf": "empty",
  },
  plugins: [
    {
      name: "no-editor-workers",
      setup(b) {
        b.onLoad({ filter: /\.worker\.js$/ }, () => ({
          contents: "export default class {}",
        }));
      },
    },
    {
      name: "virtual-wiki-docs",
      setup(b) {
        b.onResolve({ filter: /^virtual:wiki-docs$/ }, () => ({
          path: "wiki-docs",
          namespace: "virtual",
        }));
        b.onLoad({ filter: /.*/, namespace: "virtual" }, () => ({
          contents: "export default {};",
          loader: "js",
        }));
      },
    },
  ],
  logLevel: "error",
});
// The app's stylesheets in main.tsx's order, then the pages' own.
const sheets = [
  ...fs
    .readFileSync(path.join(web, "src", "main.tsx"), "utf8")
    .matchAll(/import "\.\/([^"]+\.css)"/g),
].map((m) => m[1]);
const css = [
  ...sheets.map((f) => fs.readFileSync(path.join(web, "src", f), "utf8")),
  fs.existsSync(path.join(dir, "page.css"))
    ? fs.readFileSync(path.join(dir, "page.css"), "utf8")
    : "",
].join("\n");
const html = `<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Action hierarchy</title><link rel="stylesheet" href="/page.css"><div id="root"></div><script src="/page.js"></script></html>`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
let failed = 0;
const errors = [];

// open shows one page with its own answers by path (without /api); every
// change it sends is in page.sent.
async function open(name, answers, width = 1280) {
  const page = await browser.newPage({ viewport: { width, height: 800 } });
  page.setDefaultTimeout(8000);
  page.sent = [];
  page.on("pageerror", (e) => errors.push(`${name}: ${e.message}`));
  await page.route("http://wmi.test/**", async (route) => {
    const url = new URL(route.request().url());
    if (url.pathname === "/")
      return route.fulfill({ contentType: "text/html", body: html });
    if (url.pathname === "/page.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: fs.readFileSync(path.join(dir, "page.js"), "utf8"),
      });
    if (url.pathname === "/page.css")
      return route.fulfill({ contentType: "text/css", body: css });
    const at = url.pathname.replace(/^\/api/, "");
    // What a change affects is read with a POST.
    if (route.request().method() !== "GET" && at !== "/inventory/impact")
      page.sent.push(`${route.request().method()} ${at}`);
    const a = answers[at];
    return a === undefined
      ? route.fulfill({ status: 404, json: { error: "Not found" } })
      : route.fulfill({ json: a });
  });
  await page.goto("http://wmi.test/?page=" + name);
  return page;
}
const shot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(250);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
async function check(name, fn) {
  try {
    await fn();
    console.log("ok  ", name);
  } catch (e) {
    failed++;
    console.error("FAIL", name, "\n    ", e.message);
  }
}

const long = "a-very-long-name-that-goes-on-".repeat(4).slice(0, 120);
const button = (scope, name) =>
  scope.getByRole("button", { name, exact: true });

// menuOf opens a target's menu and checks its shape: a labelled menu, the
// destructive items after the separator, every target at least 24 px.
async function menuOf(page, target, danger) {
  const trigger = button(page, "More actions for " + target);
  await trigger.click();
  const menu = page.getByRole("menu");
  await menu.waitFor();
  const { after, small } = await menu.evaluate((list) => {
    const items = [...list.querySelectorAll('button[role="menuitem"]')];
    const rule = list.querySelector('[role="separator"]');
    return {
      after: items
        .filter(
          (b) =>
            !rule ||
            rule.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING,
        )
        .map((b) => b.textContent),
      small: items.filter((b) => b.getBoundingClientRect().height < 24).length,
    };
  });
  assert.deepEqual(after, danger);
  assert.equal(small, 0, "menu targets under 24 px");
  return { menu, trigger };
}
const item = (menu, name) => menu.getByRole("menuitem", { name, exact: true });

// fits checks that nothing widens the page and no control is under 24 px or
// without a name.
async function fits(page) {
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  assert.ok(wide <= 0, `the page is ${wide}px too wide`);
  const bad = await page
    .locator(":is(.action-group, .danger-group) :is(button, a)")
    .evaluateAll((all) =>
      all
        .filter((b) => {
          const r = b.getBoundingClientRect();
          return (
            r.width < 24 ||
            r.height < 24 ||
            !(b.getAttribute("aria-label") || b.textContent.trim())
          );
        })
        .map((b) => b.outerHTML.slice(0, 120)),
    );
  assert.deepEqual(bad, []);
}
const top = (locator) =>
  locator.evaluate((e) => Math.round(e.getBoundingClientRect().top));

const container = (name) => ({
  Id: name,
  Names: ["/" + name],
  Image: "nginx",
  State: "running",
  Status: "Up",
  Ports: [],
  Labels: {},
});
const containers = {
  "/environments/s1/containers/page": {
    items: ["web", long].map(container),
    total: 2,
    offset: 0,
    limit: 50,
    states: { running: 2 },
  },
};

await check("Containers: two actions, the rest in a grouped menu", async () => {
  const p = await open("containers", containers);
  await p.getByText("2 of 2 containers").waitFor();
  await shot(p, "containers");
  await button(p, "Restart web").waitFor();
  await button(p, "Logs of web").waitFor();
  await fits(p);
  const { menu, trigger } = await menuOf(p, "web", [
    "Stop",
    "Kill or Send a Signal",
    "Remove",
  ]);
  await shot(p, "containers-menu");
  await item(menu, "Stop").click();
  const dialog = p.getByRole("dialog", { name: "Stop Container “web”?" });
  await dialog.getByText("Affects 1 container on edge.").waitFor();
  await shot(p, "containers-stop");
  assert.deepEqual(p.sent, []);
  await button(dialog, "Cancel").click();
  await dialog.waitFor({ state: "detached" });
  assert.ok(
    await trigger.evaluate((b) => b === document.activeElement),
    "focus is back on the menu's button",
  );
  await p.close();
});

await check("Containers: the menu works from the keyboard", async () => {
  const p = await open("containers", containers);
  const trigger = button(p, "More actions for web");
  await trigger.focus();
  await p.keyboard.press("Enter");
  await p.getByRole("menu").waitFor();
  await p.keyboard.press("End");
  const focused = () => p.evaluate(() => document.activeElement.textContent);
  assert.equal(await focused(), "Remove");
  await p.keyboard.press("ArrowDown");
  assert.notEqual(await focused(), "Remove");
  await p.keyboard.press("Escape");
  await p.getByRole("menu").waitFor({ state: "detached" });
  assert.ok(await trigger.evaluate((b) => b === document.activeElement));
  await p.close();
});

await check(
  "Containers: a bulk removal names its count and server",
  async () => {
    const p = await open("containers", containers);
    await p.getByText("2 of 2 containers").waitFor();
    for (const box of await p.locator("tbody input[type=checkbox]").all())
      await box.check();
    const group = p.getByRole("group", { name: "Destructive actions" });
    await shot(p, "containers-selected");
    await button(group, "Remove Selected").click();
    const dialog = p.getByRole("dialog", { name: "Remove 2 Containers?" });
    await dialog.getByText("Affects 2 containers on edge.").waitFor();
    await shot(p, "containers-remove");
    await p.close();
  },
);

const repo = (id, name) => ({
  id,
  name,
  url: "https://git.example.com/team/" + id,
  remote: "git.example.com/team/" + id,
  provider: "generic",
  accountId: "a1",
  branch: "main",
  commit: "",
  composePath: "compose.yaml",
  environmentId: "s1",
  project: "shop",
  webhook: true,
  autoDeploy: false,
  repositoryFiles: false,
  version: 1,
  lastCommit: "0123456789abcdef",
  syncedAt: new Date().toISOString(),
});

await check("Git: cards keep Delete in the menu, dialogs name it", async () => {
  const p = await open("git", {
    "/git/repositories": [repo("r1", "shop"), repo("r2", long)],
    "/git/accounts": [
      {
        id: "a1",
        name: "deploy-bot",
        address: "https://git.example.com",
        username: "bot",
        hasToken: true,
        hasCA: false,
      },
    ],
  });
  await p.getByText("shop").first().waitFor();
  await shot(p, "git");
  await button(p, "Deploy shop").click();
  await p
    .getByRole("dialog", { name: "Deploy “shop” From Git?" })
    .getByText("Affects 1 compose project on edge.")
    .waitFor();
  await p.keyboard.press("Escape");
  await fits(p);
  const { menu } = await menuOf(p, "shop", ["New Webhook Secret", "Delete"]);
  await shot(p, "git-menu");
  await item(menu, "Delete").click();
  await p
    .getByRole("dialog", { name: "Delete Git Repository “shop”?" })
    .waitFor();
  assert.deepEqual(p.sent, []);
  await p.close();
});

const host = {
  hostname: "edge",
  operatingSystem: "Linux",
  osType: "linux",
  kernel: "6",
  architecture: "x86_64",
  cpus: 4,
  memory: 8 << 20,
  engine: "Docker",
  engineVersion: "27",
  apiVersion: "1.47",
  storageDriver: "overlay2",
  driverStatus: [],
  loggingDriver: "json-file",
  cgroupDriver: "systemd",
  cgroupVersion: "2",
  rootDir: "/var/lib/docker",
  defaultRuntime: "runc",
  runtimes: ["runc"],
  securityOptions: [],
  containers: 2,
  images: 2,
  plugins: {
    volume: [],
    network: [],
    log: [],
    authorization: [],
    managed: [],
  },
  management: { enabled: true, available: true, reason: "" },
  status: null,
};
const files = {
  "/environments/s1/host": host,
  "/environments/s1/host/files": {
    path: "/srv/" + long,
    entries: [long, ...Array.from({ length: 60 }, (_, i) => `file-${i}`)].map(
      (name) => ({
        name,
        type: "file",
        size: 10,
        mode: "-rw-r--r--",
        modified: new Date().toISOString(),
      }),
    ),
    truncated: false,
  },
  "/environments/s1/host/files/settings": {
    hostManagement: true,
    allowChanges: true,
  },
  "/ssh-servers": [],
};

await check("Hosts, Files: server and path stay in view", async () => {
  const p = await open("hosts", files);
  await p.getByRole("tab", { name: "Files" }).click();
  await button(p, "Download file-0").waitFor();
  await shot(p, "files");
  await fits(p);
  await p.getByLabel("Select file-50").check();
  await p.getByLabel("Select file-51").check();
  await button(p, "Download file-55").scrollIntoViewIfNeeded();
  await p.waitForTimeout(300);
  await shot(p, "files-scrolled");
  // The server's bar, then the folder and what the selection can do.
  const bar = p.locator(".context-line");
  assert.equal(await top(bar), 0);
  assert.match(await bar.textContent(), /edge/);
  const context = p.locator(".file-context");
  assert.equal(await top(context), 44);
  await context.locator('[aria-current="location"]').waitFor();
  const group = p.getByRole("group", { name: "Destructive actions" });
  await button(group, "Delete").click();
  const many = p.getByRole("dialog", { name: "Delete 2 Items?" });
  await many.getByText(`Affects 2 items in /srv/${long} on edge.`).waitFor();
  await many.getByRole("button", { name: "Delete 2 Items" }).waitFor();
  await shot(p, "files-delete");
  await p.keyboard.press("Escape");
  const { menu } = await menuOf(p, "file-55", ["Delete"]);
  await item(menu, "Delete").click();
  await p.getByRole("dialog", { name: "Delete File “file-55”?" }).waitFor();
  assert.deepEqual(p.sent, []);
  await p.close();
});

const repository = (id, name) => ({
  id,
  name,
  kind: "local",
  config: { path: "/backups/" + id },
  url: "/backups/" + id,
  hasPassword: true,
  envKeys: [],
  policies: 1,
  version: 1,
  createdAt: new Date().toISOString(),
  enabled: true,
  immutability: "",
  check: null,
  passwordSecret: "",
  sharedEnv: {},
  snapshots: 3,
  importedAt: null,
  importedBy: "",
  syncedAt: null,
  syncError: "",
  verify: null,
  verifySchedule: null,
  size: null,
  active: null,
  queue: [],
});

await check(
  "Backups: repository rows keep Restore and Delete apart",
  async () => {
    const p = await open("backups", {
      "/backup-repositories": [
        repository("b1", "offsite"),
        repository("b2", long),
      ],
      "/backup-repositories/settings": { deadlineSeconds: 3600 },
      "/stack-values": [],
    });
    await p.getByText("offsite").first().waitFor();
    await shot(p, "backups");
    await button(p, "Test offsite").waitFor();
    await button(p, "Edit offsite").waitFor();
    await fits(p);
    const { menu } = await menuOf(p, "offsite", ["Restore", "Delete"]);
    await shot(p, "backups-menu");
    await item(menu, "Delete").click();
    await p
      .getByRole("dialog", { name: "Delete Backup Repository “offsite”?" })
      .waitFor();
    assert.deepEqual(p.sent, []);
    await p.close();
  },
);

const guest = {
  guest: {
    vmid: 101,
    name: long,
    type: "qemu",
    node: "node-a",
    status: "running",
    template: false,
    cpu: 0.1,
    maxCpu: 2,
    mem: 1 << 30,
    maxMem: 2 ** 31,
    disk: 0,
    maxDisk: 2 ** 34,
    uptime: 90000,
    tags: [],
    volumes: Array.from({ length: 40 }, (_, i) => ({
      key: "scsi" + i,
      storage: "local",
      volume: "disk-" + i,
      size: "8G",
    })),
    configOk: true,
  },
  status: "running",
  qmpStatus: "running",
  lock: "",
  haState: "",
  uptime: 90000,
  ips: [],
  snapshots: [],
  current: "",
  server: null,
  operations: [],
  errors: [],
};

for (const width of [1280, 390])
  await check(
    `Proxmox guest at ${width}px: header, menu and sticky name`,
    async () => {
      const p = await open("guest", { "/proxmox/c1/guests/101": guest }, width);
      await p.getByRole("heading", { level: 1 }).getByText(long).waitFor();
      await shot(p, `guest-${width}`);
      await fits(p);
      const { menu } = await menuOf(p, long, [
        "Shut Down",
        "Reboot",
        "Stop",
        "Reset",
        "Convert to Template…",
        "Delete…",
      ]);
      await shot(p, `guest-menu-${width}`);
      await item(menu, "Shut Down").click();
      const dialog = p.getByRole("alertdialog", {
        name: `Shut Down Guest “${long}”?`,
      });
      await dialog.getByText("Affects 1 guest on node node-a.").waitFor();
      await shot(p, `guest-shut-down-${width}`);
      assert.deepEqual(p.sent, []);
      await button(dialog, "Cancel").click();
      await p.evaluate(() => window.scrollTo(0, 900));
      const bar = p.locator(".context-line");
      await bar.waitFor();
      assert.equal(await top(bar), 0);
      const text = await bar.textContent();
      for (const part of ["Lab", "node-a", long, "Virtual Machine"])
        assert.ok(text.includes(part), `${part} is in the bar`);
      await shot(p, `guest-scrolled-${width}`);
      await fits(p);
      await p.close();
    },
  );

await browser.close();
if (errors.length) {
  failed++;
  console.error("Page errors:\n" + errors.join("\n"));
}
if (failed) process.exitCode = 1;
else console.log("All action hierarchy checks passed.");
