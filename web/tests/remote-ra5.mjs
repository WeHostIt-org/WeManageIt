// Remote Access RA5 in a real browser against the built app (npm run
// build), with Core's API mocked: an SFTP connection opens a file browser
// that shows host names as text only, offers downloads only within the
// policy and uploads the raw file; a port forward shows the CLI command
// and opens nothing; the owner of a session shares typing and takes it
// back; a person who may type sees Join and Type; Teleport sessions link
// to https players only; the policy editor's RA5 controls; 390px screens.
//
//   node tests/remote-ra5.mjs [dist]
//
// WMI_SHOTS names a folder for screenshots at 1440 and 390 px.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const web = path.join(here, "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_SHOTS || "";
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};

const conn = (over) => ({
  id: "server:e1",
  source: "inventory",
  name: "edge-01",
  folderId: "servers",
  protocol: "ssh",
  environmentId: "e1",
  environment: "edge-01",
  port: 22,
  tags: [],
  favourite: false,
  launchable: true,
  access: "open",
  ...over,
});
const catalogue = (manage) => ({
  manage,
  folders: [
    { id: "servers", name: "Servers", automatic: true },
    { id: "f1", name: "Databases" },
  ],
  connections: [
    conn({}),
    conn({
      id: "s1",
      source: "saved",
      name: "Orders files",
      folderId: "f1",
      protocol: "sftp",
      host: "db.example.com",
      port: 22,
      credentialName: "orders-ssh",
    }),
    conn({
      id: "p1",
      source: "saved",
      name: "Orders DB",
      folderId: "f1",
      protocol: "tcp",
      host: "db.example.com",
      port: 5432,
    }),
  ],
});
const now = new Date().toISOString();
const listing = {
  path: "/home/ops",
  transfer: true,
  limitMb: 10,
  blocked: ["exe"],
  scanned: true,
  readOnly: false,
  entries: [
    {
      name: "logs",
      path: "/home/ops/logs",
      dir: true,
      size: 4096,
      mode: "drwxr-xr-x",
      modified: now,
    },
    {
      name: '<img src=x onerror="window.pwned=1">.txt',
      path: "/home/ops/odd.txt",
      dir: false,
      size: 12,
      mode: "-rw-r--r--",
      modified: now,
    },
    {
      name: "notes.txt",
      path: "/home/ops/notes.txt",
      dir: false,
      size: 2048,
      mode: "-rw-r--r--",
      modified: now,
    },
    {
      name: "setup.exe",
      path: "/home/ops/setup.exe",
      dir: false,
      size: 900,
      mode: "-rwxr-xr-x",
      modified: now,
    },
  ],
};
const sessions = [
  {
    id: "rs1",
    terminalId: "t9",
    connectionId: "server:e1",
    name: "edge-01",
    environmentId: "e1",
    target: "edge-01",
    protocol: "ssh",
    userId: "u1",
    username: "pat",
    startedAt: now,
    endedAt: null,
    endReason: "",
    exitCode: null,
    live: true,
    recorded: true,
    canWatch: true,
    canTerminate: true,
    canShare: true,
    typists: [],
  },
  {
    id: "rs2",
    terminalId: "t8",
    connectionId: "server:e1",
    name: "edge-01 (sam)",
    environmentId: "e1",
    target: "edge-01",
    protocol: "ssh",
    userId: "u2",
    username: "sam",
    startedAt: now,
    endedAt: null,
    endReason: "",
    exitCode: null,
    live: true,
    recorded: true,
    canWatch: true,
    canTerminate: false,
    canType: true,
    typists: [{ id: "u1", name: "pat" }],
  },
];
const teleport = [
  {
    connection: "c1",
    connectionName: "prod-cluster",
    id: "tp1",
    node: "web-01",
    user: "alex",
    login: "root",
    startedAt: now,
    recordingUrl: "https://teleport.example.com/web/cluster/x/session/tp1",
  },
  {
    connection: "c1",
    connectionName: "prod-cluster",
    id: "tp2",
    node: "web-02",
    user: "kim",
    login: "ubuntu",
    startedAt: now,
    endedAt: now,
    recordingUrl: "javascript:alert(1)",
  },
];

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE || process.env.WMI_BROWSER
    ? {
        executablePath:
          process.env.WMI_BROWSER_EXECUTABLE || process.env.WMI_BROWSER,
      }
    : { channel: "msedge" }),
});
async function session(role, width = 1440, height = 900) {
  const calls = [];
  const context = await browser.newContext({ viewport: { width, height } });
  await context.route("http://wmi.test/**", async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        url.pathname === "/" ? "index.html" : url.pathname,
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    calls.push({
      method: req.method(),
      path: p,
      query: url.search,
      body: req.postDataBuffer(),
      type: req.headers()["content-type"],
    });
    const json = (body, status = 200) =>
      route.fulfill({
        status,
        contentType: "application/json",
        body: JSON.stringify(body),
      });
    const admin = role === "admin";
    if (p === "/me")
      return json({ id: "u1", username: "pat", role, displayName: "Pat" });
    if (p === "/events") return route.abort();
    if (p === "/tenancy/me") return route.fulfill({ status: 404 });
    if (p === "/auth/status") return json({ setupRequired: false });
    if (p === "/settings")
      return json({ instanceName: "WeManageIt", refreshSeconds: 60 });
    if (p === "/remote/connections") return json(catalogue(admin));
    if (p === "/terminals" && req.method() === "POST")
      return json(
        {
          id: "t2",
          name: "Orders files",
          service: "files",
          recorded: true,
          state: "running",
        },
        201,
      );
    if (p === "/remote/files/t2") return json(listing);
    if (p === "/remote/files/t2/upload")
      return json({
        path: "/home/ops/new.txt",
        bytes: 5,
        sha256:
          "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824",
      });
    if (p === "/remote/sessions") return json(sessions);
    if (p.startsWith("/remote/sessions/rs1/typists")) return json({ ok: true });
    if (p === "/remote/teleport-sessions")
      return admin ? json(teleport) : json({ error: "Not found" }, 404);
    if (p === "/remote/policies")
      return req.method() === "POST" ? json({ id: "pol1" }, 201) : json([]);
    if (p === "/remote/change-windows")
      return json([
        { id: "w1", title: "Weekend maintenance", mode: "block", on: false },
      ]);
    if (p === "/remote/access-settings")
      return json({
        approvalWorkspace: "",
        requestMaxMinutes: 240,
        requestWaitHours: 24,
        breakGlassMinutes: 60,
        reviewDays: 90,
      });
    if (p === "/iam/groups") return json([]);
    if (p === "/users")
      return json([
        { id: "u1", username: "pat" },
        { id: "u2", username: "sam" },
      ]);
    if (
      req.method() === "GET" &&
      /^\/(environments|invitations|plugins|websites\/sites|workspaces)$/.test(
        p,
      )
    )
      return json([]);
    return route.fulfill({ status: 404, body: "{}" });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  return { context, page, calls, errors };
}
async function open(page, errors, hash, heading) {
  await page.goto("http://wmi.test/" + hash);
  await page
    .getByRole("heading", { name: heading })
    .first()
    .waitFor({ timeout: 15000 })
    .catch(async (e) => {
      console.error(
        errors,
        (await page.locator("body").innerText()).slice(0, 800),
      );
      throw e;
    });
}
async function shot(page, name) {
  if (shots) await page.screenshot({ path: path.join(shots, name) });
}
async function fits(page) {
  return page.evaluate(
    () => document.documentElement.scrollWidth <= window.innerWidth + 1,
  );
}

// Someone who is not an administrator: files, a forward and sharing.
for (const [width, suffix] of [
  [1440, "1440"],
  [390, "390"],
]) {
  const { context, page, calls, errors } = await session(
    "viewer",
    width,
    width === 390 ? 844 : 900,
  );
  await open(page, errors, "#Remote%20connections", "Remote Connections");
  await page.getByRole("button", { name: "Open Orders files" }).click();
  const files = page.getByLabel("Files on Orders files");
  await files.getByText("notes.txt").waitFor();
  // Host names are text, never markup.
  await files.getByText('<img src=x onerror="window.pwned=1">.txt').waitFor();
  assert.equal(await page.evaluate(() => window.pwned), undefined);
  assert.equal(await files.locator("img").count(), 0, "no markup from a name");
  // Downloads only within the policy: a blocked type has none.
  const download = files.getByRole("link", { name: "Download notes.txt" });
  assert.equal(
    await download.getAttribute("href"),
    "/api/remote/files/t2/download?path=%2Fhome%2Fops%2Fnotes.txt",
  );
  assert.equal(
    await files.getByRole("link", { name: "Download setup.exe" }).count(),
    0,
    "a blocked file type offers no download",
  );
  await files.getByText("Downloads are scanned for malware first.").waitFor();
  // Upload sends the raw file.
  await files.locator('input[type="file"]').setInputFiles({
    name: "new.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("hello"),
  });
  await files.getByText(/Uploaded new\.txt/).waitFor();
  const up = calls.find((c) => c.path === "/remote/files/t2/upload");
  assert.equal(up.method, "PUT");
  assert.equal(up.query, "?path=%2Fhome%2Fops%2Fnew.txt");
  assert.equal(up.body.toString(), "hello");
  assert.equal(up.type, "application/octet-stream");
  // A blocked type is refused before it is sent.
  await files.locator('input[type="file"]').setInputFiles({
    name: "tool.exe",
    mimeType: "application/octet-stream",
    buffer: Buffer.from("MZ"),
  });
  await files.getByText(/blocks files like tool\.exe/).waitFor();
  assert.equal(
    calls.filter((c) => c.path === "/remote/files/t2/upload").length,
    1,
  );
  await files.getByRole("button", { name: "Up One Folder" }).waitFor();
  assert.ok(await fits(page), "the file browser fits " + suffix);
  await files.scrollIntoViewIfNeeded();
  await shot(page, `remote-files-${suffix}.png`);

  // A port forward shows the command and opens nothing.
  const before = calls.filter((c) => c.path === "/terminals").length;
  await page.getByRole("button", { name: "Open Orders DB" }).click();
  const dialog = page.getByRole("dialog");
  await dialog
    .getByText('wmi remote forward "Orders DB" --listen 127.0.0.1:5432')
    .waitFor();
  assert.equal(calls.filter((c) => c.path === "/terminals").length, before);
  assert.ok(await fits(page), "the forward dialog fits " + suffix);
  await shot(page, `remote-forward-${suffix}.png`);
  await dialog.getByRole("button", { name: "Done" }).click();

  // Sessions: share typing in your own, join one you may type in.
  await open(page, errors, "#Remote%20sessions", "Remote Sessions");
  await page
    .getByRole("button", { name: "Join edge-01 (sam) And Type" })
    .waitFor();
  await page.getByText("Others Typing: pat").waitFor();
  assert.equal(
    await page.getByRole("heading", { name: "Teleport Sessions" }).count(),
    0,
    "Teleport sessions are for platform administrators",
  );
  await page.getByRole("button", { name: "Share Typing in edge-01" }).click();
  const share = page.getByRole("dialog");
  await share.getByText("Only you type in this session.").waitFor();
  await share.getByLabel("Person").selectOption("user:u2");
  await share.getByRole("button", { name: "Let Them Type" }).click();
  await share.getByRole("button", { name: "Stop sam Typing" }).waitFor();
  const add = calls.find(
    (c) => c.path === "/remote/sessions/rs1/typists" && c.method === "POST",
  );
  assert.equal(JSON.parse(add.body.toString()).userId, "u2");
  assert.ok(await fits(page), "the share dialog fits " + suffix);
  await shot(page, `remote-share-typing-${suffix}.png`);
  await share.getByRole("button", { name: "Stop sam Typing" }).click();
  await share.getByText("Only you type in this session.").waitFor();
  assert.ok(
    calls.some(
      (c) =>
        c.method === "DELETE" && c.path === "/remote/sessions/rs1/typists/u2",
    ),
    "typing taken back",
  );
  await share.getByRole("button", { name: "Done" }).click();
  assert.deepEqual(errors, []);
  await context.close();
}

// An administrator: Teleport sessions and the policy editor's RA5 parts.
for (const [width, suffix] of [
  [1440, "1440"],
  [390, "390"],
]) {
  const { context, page, calls, errors } = await session(
    "admin",
    width,
    width === 390 ? 844 : 900,
  );
  await open(page, errors, "#Remote%20sessions", "Remote Sessions");
  await page.getByRole("heading", { name: "Teleport Sessions" }).waitFor();
  const links = page.getByRole("link", { name: /In Teleport/ });
  assert.equal(await links.count(), 1, "only https players are linked");
  assert.equal(
    await links.first().getAttribute("href"),
    teleport[0].recordingUrl,
  );
  assert.equal(await links.first().getAttribute("rel"), "noopener noreferrer");
  await page
    .getByRole("heading", { name: "Teleport Sessions" })
    .scrollIntoViewIfNeeded();
  assert.ok(await fits(page), "sessions fit " + suffix);
  await shot(page, `remote-teleport-${suffix}.png`);

  await open(page, errors, "#Access%20policies", "Access Policies");
  await page.getByRole("button", { name: "New Policy" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor();
  await dialog
    .getByRole("textbox", { name: /^Name/ })
    .first()
    .fill("Guard Rails");
  await dialog
    .getByLabel("Applies To", { exact: true })
    .selectOption("user:u2");
  await dialog.getByLabel("Allow File Transfer", { exact: true }).check();
  await dialog.getByLabel("Largest File (MB)", { exact: true }).fill("10");
  await dialog
    .getByLabel("Blocked File Types", { exact: true })
    .fill(".EXE, ps1");
  await dialog.getByLabel("Scan Files for Malware", { exact: true }).check();
  await dialog.getByLabel("Allow Shared Typing", { exact: true }).check();
  await dialog.getByRole("button", { name: "Add Command Rule" }).click();
  await dialog.getByLabel("Pattern 1", { exact: true }).fill("^drop\\s");
  await dialog.getByLabel("Action", { exact: true }).selectOption("alert");
  await dialog
    .getByLabel("Open During These Windows", { exact: true })
    .selectOption("w1");
  await dialog
    .getByLabel("Close Connections During Change Freezes", { exact: true })
    .check();
  await dialog
    .getByLabel("Allow Shared Typing", { exact: true })
    .scrollIntoViewIfNeeded();
  assert.ok(await fits(page), "the policy editor fits " + suffix);
  await shot(page, `policy-ra5-${suffix}.png`);
  await dialog.getByRole("button", { name: "Save Policy" }).click();
  await dialog.waitFor({ state: "detached" });
  const saved = JSON.parse(
    calls
      .find((c) => c.path === "/remote/policies" && c.method === "POST")
      .body.toString(),
  );
  assert.equal(saved.sharedTyping, true);
  assert.equal(saved.scanFiles, true);
  assert.equal(saved.changeFreezes, true);
  assert.equal(saved.transferMb, 10);
  assert.deepEqual(saved.blockedExtensions, ["exe", "ps1"]);
  assert.deepEqual(saved.commands, [{ pattern: "^drop\\s", action: "alert" }]);
  assert.deepEqual(saved.changeWindows, ["w1"]);
  assert.deepEqual(errors, []);
  await context.close();
}

await browser.close();
console.log("Remote Access RA5: all checks passed");
