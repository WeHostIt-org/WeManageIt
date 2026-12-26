// Remote Access's Remote Sessions and Session Recordings pages in a real
// browser against the built app (npm run build), with Core's API mocked:
// the session list with its Recorded badge, the replay of a recording
// whose output holds markup (it must stay text and run nothing), search in
// the output, the recording settings, what a person who is not an
// administrator sees, and a 390px screen.
//
//   node tests/remote-recordings.mjs [dist]
//
// WMI_SHOTS names a folder for screenshots at 1440 and 390 px.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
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

const rec = "0a1b2c3d-0000-4000-8000-00000000abcd";
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();
const sessions = [
  {
    id: "5e000000-0000-4000-8000-000000000001",
    terminalId: "t1",
    connectionId: "server:e1",
    name: "edge-01",
    environmentId: "e1",
    target: "edge-01",
    protocol: "ssh",
    userId: "u2",
    username: "sam",
    startedAt: iso(now - 12 * 60000),
    endedAt: null,
    endReason: "",
    exitCode: null,
    live: true,
    recorded: true,
    canWatch: true,
    canTerminate: true,
  },
  {
    id: "5e000000-0000-4000-8000-000000000002",
    terminalId: "t0",
    connectionId: "c1",
    name: "Deploy shell",
    environmentId: "e2",
    target: "deploy on build-02",
    protocol: "ssh",
    userId: "u1",
    username: "pat",
    startedAt: iso(now - 3 * 3600000),
    endedAt: iso(now - 2.5 * 3600000),
    endReason: "Exited with code 0",
    exitCode: 0,
    live: false,
    recorded: true,
    recordingId: rec,
    canWatch: true,
    canTerminate: false,
  },
  {
    id: "5e000000-0000-4000-8000-000000000003",
    terminalId: "t2",
    connectionId: "server:e3",
    name: "edge-03",
    environmentId: "e3",
    target: "edge-03",
    protocol: "ssh",
    userId: "u3",
    username: "lee",
    startedAt: iso(now - 5 * 60000),
    endedAt: null,
    endReason: "",
    exitCode: null,
    live: true,
    recorded: false,
    canWatch: false,
    canTerminate: false,
    replica: "core-b",
    elsewhere: true,
    note: "Another Core (core-b) runs this session. Requests go to the active Core, so it cannot be watched or ended from here; it ends when that Core stops.",
  },
];
const recording = (manage) => ({
  id: rec,
  sessionId: sessions[1].id,
  connectionId: "c1",
  name: "Deploy shell",
  target: "deploy on build-02",
  protocol: "ssh",
  username: "pat",
  state: "complete",
  stopReason: "",
  required: true,
  inputRecorded: false,
  bytes: 18432,
  rawBytes: 61000,
  events: 6,
  chunks: 2,
  durationMs: 1800000,
  cols: 100,
  rows: 30,
  legalHold: manage,
  holdReason: manage ? "Case 7" : "",
  createdAt: sessions[1].startedAt,
  endedAt: sessions[1].endedAt,
  expiresAt: iso(now + 89 * 86400000),
  manage,
  parts: 1,
});
// Output from a host may hold anything: markup, scripts, links.
const cast = [
  JSON.stringify({ version: 2, width: 100, height: 30, title: "Deploy shell" }),
  JSON.stringify([0, "r", "100x30"]),
  JSON.stringify([0, "o", "\x1b[2m[This session is recorded]\x1b[0m\r\n"]),
  JSON.stringify([0.2, "o", "deploy@build-02:~$ ./release.sh\r\n"]),
  JSON.stringify([
    1.5,
    "o",
    "<img src=x onerror=window.__pwned=1><script>window.__pwned=2</script>\r\n",
  ]),
  JSON.stringify([
    9,
    "o",
    "\x1b]8;;javascript:window.__pwned=3\x1b\\link\x1b]8;;\x1b\\\r\n",
  ]),
  JSON.stringify([12, "o", "Release 4.2 done\r\n"]),
].join("\n");

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE || process.env.WMI_BROWSER
    ? {
        executablePath:
          process.env.WMI_BROWSER_EXECUTABLE || process.env.WMI_BROWSER,
      }
    : { channel: "msedge" }),
});
async function session(role) {
  const calls = [];
  const context = await browser.newContext({
    viewport: { width: 1440, height: 900 },
  });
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
    calls.push({ method: req.method(), path: p, body: req.postData() });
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
    if (p === "/remote/sessions")
      return json(admin ? sessions : [{ ...sessions[1], canTerminate: false }]);
    if (p === "/remote/recordings") return json([recording(admin)]);
    if (p === "/remote/recordings/" + rec) return json(recording(admin));
    if (p === `/remote/recordings/${rec}/verify`)
      return json({
        ok: true,
        status: "verified",
        chunks: 2,
        brokenAt: null,
        problem: "",
        audited: true,
      });
    if (p === `/remote/recordings/${rec}/cast`)
      return route.fulfill({
        status: 200,
        contentType: "application/x-asciicast",
        headers: { "content-security-policy": "sandbox; default-src 'none'" },
        body: cast,
      });
    if (p === "/remote/recording-settings")
      return admin
        ? json({
            mode: "required",
            allTerminals: false,
            recordInput: false,
            retentionDays: 90,
            maxSizeMb: 64,
            maxHours: 12,
            storageGb: 20,
          })
        : json({ error: "Only administrators" }, 403);
    // The shell's own reads: empty, so no error shows over the page.
    if (
      req.method() === "GET" &&
      /^\/(environments|workspaces|invitations|plugins|websites\/sites)$/.test(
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

// An administrator.
{
  const { context, page, calls, errors } = await session("admin");
  await open(page, errors, "#Remote%20sessions", "Remote Sessions");
  const rows = page.locator("tbody tr");
  await rows.first().waitFor();
  assert.equal(await rows.count(), 3);
  assert.ok(await page.getByText("Live", { exact: true }).first().isVisible());
  // A session another Core runs is listed, with why it cannot be reached.
  assert.ok(
    await page
      .getByText(/Another Core \(core-b\) runs this session/)
      .isVisible(),
  );
  assert.equal(
    await page.getByRole("button", { name: "Watch edge-03 Live" }).count(),
    0,
  );
  assert.equal(await page.getByText("Recorded", { exact: true }).count(), 2);
  assert.ok(
    await page.getByRole("button", { name: /Watch/ }).first().isVisible(),
  );
  await shot(page, "remote-sessions-1440.png");

  // End Session asks for a reason first.
  await page
    .getByRole("button", { name: /End Session/ })
    .first()
    .click();
  await page.getByRole("dialog").waitFor();
  await shot(page, "remote-end-session-1440.png");
  await page.getByRole("button", { name: "Cancel" }).click();

  await open(page, errors, "#Session%20recordings", "Session Recordings");
  await page.locator("tbody tr").first().waitFor();
  assert.ok(await page.getByText("Legal Hold", { exact: true }).isVisible());
  await shot(page, "session-recordings-1440.png");

  // Replay: the markup in the output stays text and runs nothing.
  await page
    .getByRole("button", { name: /Replay/ })
    .first()
    .click();
  await page.getByText("Verified").first().waitFor({ timeout: 15000 });
  await page.getByRole("button", { name: "Play", exact: true }).click();
  await page.waitForTimeout(2500);
  await page.getByRole("button", { name: "Pause", exact: true }).click();
  const pwned = await page.evaluate(() => window.__pwned ?? null);
  assert.equal(pwned, null, "replayed output ran as code");
  assert.equal(
    await page.locator(".replay-screen img, .replay-screen script").count(),
    0,
    "replayed output became markup",
  );
  await page.getByLabel("Search Output").fill("release");
  await page.getByRole("list", { name: "Matches" }).waitFor();
  assert.equal(
    await page.getByRole("list", { name: "Matches" }).locator("li").count(),
    2,
  );
  await shot(page, "session-replay-1440.png");
  const reads = calls.filter((c) => c.path.endsWith("/cast")).length;
  assert.equal(reads, 1, "the recording is read once per replay");

  // Recording settings.
  await open(page, errors, "#Session%20recordings", "Session Recordings");
  await page.getByRole("button", { name: "Recording Settings" }).click();
  await page.getByRole("dialog").waitFor();
  assert.equal(
    await page.getByLabel("Record Sessions").inputValue(),
    "required",
  );
  await shot(page, "recording-settings-1440.png");
  await page.getByRole("button", { name: "Cancel" }).click();

  // 390px: nothing wider than the screen.
  await page.setViewportSize({ width: 390, height: 844 });
  // A fresh load, so the menu starts closed as on a phone.
  await page.reload();
  await open(page, errors, "#Remote%20sessions", "Remote Sessions");
  await page.locator("tbody tr").first().waitFor();
  assert.ok(await fits(page), "Remote Sessions fits a 390px screen");
  await shot(page, "remote-sessions-390.png");
  await open(page, errors, "#Session%20recordings", "Session Recordings");
  await page.locator("tbody tr").first().waitFor();
  assert.ok(await fits(page), "Session Recordings fits a 390px screen");
  await shot(page, "session-recordings-390.png");
  await page
    .getByRole("button", { name: /Replay/ })
    .first()
    .click();
  await page.getByText("Verified").first().waitFor({ timeout: 15000 });
  assert.ok(await fits(page), "the replay fits a 390px screen");
  await shot(page, "session-replay-390.png");
  await page.getByRole("button", { name: "Recording Settings" }).click();
  await page.getByRole("dialog").waitFor();
  await shot(page, "recording-settings-390.png");
  assert.deepEqual(errors, []);
  await context.close();
}

// Someone who is not an administrator: no settings, no End Session.
{
  const { context, page, errors } = await session("viewer");
  await open(page, errors, "#Session%20recordings", "Session Recordings");
  await page.locator("tbody tr").first().waitFor();
  assert.equal(
    await page.getByRole("button", { name: "Recording Settings" }).count(),
    0,
  );
  await open(page, errors, "#Remote%20sessions", "Remote Sessions");
  await page.locator("tbody tr").first().waitFor();
  assert.equal(
    await page.getByRole("button", { name: /End Session/ }).count(),
    0,
  );
  assert.deepEqual(errors, []);
  await context.close();
}

await browser.close();
console.log("Remote sessions and recordings: all checks passed");
