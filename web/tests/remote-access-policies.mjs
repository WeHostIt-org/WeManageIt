// Remote Access's access policies, requests, break-glass and reviews in a
// real browser against the built app (npm run build), with Core's API
// mocked: a connection that needs approval offers Request Access instead
// of Open, break-glass asks for a reason, the requests list, the policy
// editor and the reviews, what someone who is not an administrator sees,
// and a 390px screen.
//
//   node tests/remote-access-policies.mjs [dist]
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
const now = Date.now();
const iso = (ms) => new Date(ms).toISOString();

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
    { id: "f1", name: "Payments" },
  ],
  connections: [
    conn({}),
    conn({
      id: "c1",
      source: "saved",
      name: "Payments shell",
      folderId: "f1",
      login: "deploy",
      access: "request",
      accessNote: "This connection needs an approved access request",
      canRequest: true,
      canBreakGlass: true,
    }),
    conn({
      id: "c2",
      source: "saved",
      name: "Ledger shell",
      folderId: "f1",
      login: "ops",
      grantUntil: iso(now + 45 * 60000),
    }),
  ],
});
const policy = {
  id: "p1",
  name: "Payments Hours",
  description: "Office hours and approval for payments hosts",
  enabled: true,
  principals: ["group:g1"],
  principalNames: { "group:g1": "Operators" },
  connections: [],
  folders: ["f1"],
  tags: [],
  days: [1, 2, 3, 4, 5],
  start: "08:00",
  end: "18:00",
  timeZone: "Europe/Amsterdam",
  protocols: ["ssh"],
  clipboard: false,
  clipboardKb: 0,
  fileTransfer: false,
  transferMb: 0,
  recordingRequired: true,
  stepUp: true,
  approvalRequired: true,
  breakGlass: true,
  maxMinutes: 120,
  idleMinutes: 15,
  approverGroups: [],
  updatedBy: "pat",
  updatedAt: iso(now - 86400000),
};
const request = (over) => ({
  id: "r1",
  userId: "u2",
  username: "sam",
  connectionId: "c1",
  connectionName: "Payments shell",
  minutes: 60,
  reason: "Rotate the payment keys",
  breakGlass: false,
  state: "approved",
  createdAt: iso(now - 20 * 60000),
  waitUntil: iso(now + 86400000),
  resolvedAt: iso(now - 15 * 60000),
  expiresAt: iso(now + 45 * 60000),
  active: true,
  canCancel: false,
  canRevoke: true,
  canReview: false,
  ...over,
});
const requests = [
  request({}),
  request({
    id: "r2",
    breakGlass: true,
    username: "lee",
    userId: "u3",
    reason: "Payments are down and the on-call lead is away",
    reviewState: "pending",
    canReview: true,
  }),
  request({
    id: "r3",
    state: "pending",
    active: false,
    resolvedAt: undefined,
    expiresAt: undefined,
    canRevoke: false,
  }),
];
const reviews = {
  reviewDays: 90,
  breakGlass: [requests[1]],
  grants: [
    {
      id: "a1",
      scope: "folder",
      scopeId: "f1",
      scopeName: "Payments",
      principal: "group:g1",
      right: "connect",
      name: "Operators",
      createdBy: "pat",
      createdAt: iso(now - 200 * 86400000),
      due: true,
      unused: true,
    },
    {
      id: "a2",
      scope: "connection",
      scopeId: "server:e1",
      scopeName: "edge-01",
      principal: "user:u2",
      right: "watch",
      name: "sam",
      createdBy: "pat",
      createdAt: iso(now - 10 * 86400000),
      reviewedAt: iso(now - 5 * 86400000),
      reviewedBy: "pat",
      due: false,
      unused: false,
    },
  ],
};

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
    if (p === "/remote/connections") return json(catalogue(admin));
    if (p === "/remote/requests" && req.method() === "POST")
      return json({ id: "r9", expiresAt: iso(now + 3600000) }, 201);
    if (p === "/remote/requests")
      return json(
        url.searchParams.get("scope") === "all"
          ? requests
          : [request({ id: "r4", username: "pat", canCancel: true })],
      );
    if (p === "/remote/policies")
      return admin ? json([policy]) : json({ error: "Forbidden" }, 403);
    if (p === "/remote/access-settings")
      return json({
        approvalWorkspace: "w1",
        approvalWorkspaceName: "Operations",
        requestMaxMinutes: 240,
        requestWaitHours: 24,
        breakGlassMinutes: 60,
        reviewDays: 90,
      });
    if (p === "/remote/reviews") return json(reviews);
    if (p === "/remote/access") return json([]);
    if (p === "/workspaces") return json([{ id: "w1", name: "Operations" }]);
    if (p === "/iam/groups") return json([{ id: "g1", name: "Operators" }]);
    if (p === "/users")
      return json([
        { id: "u1", username: "pat" },
        { id: "u2", username: "sam" },
      ]);
    if (
      req.method() === "GET" &&
      /^\/(environments|invitations|plugins|websites\/sites)$/.test(p)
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

// Someone who is not an administrator: Request Access and Break Glass on
// the catalogue, their own requests, and no policy or review pages.
{
  const { context, page, calls, errors } = await session("viewer");
  await open(page, errors, "#Remote%20connections", "Remote Connections");
  await page.getByRole("button", { name: "Open edge-01" }).waitFor();
  assert.equal(
    await page.getByRole("button", { name: "Open Payments shell" }).count(),
    0,
    "a connection that needs approval offers no Open",
  );
  const ask = page.getByRole("button", {
    name: "Request Access to Payments shell",
  });
  assert.ok(await ask.isVisible());
  assert.ok(await page.getByText(/Approved until/).isVisible());
  await ask.click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor();
  await shot(page, "request-access-1440.png");
  await dialog.getByLabel("Reason").fill("Rotate the payment keys");
  await dialog.getByRole("button", { name: "Request Access" }).click();
  await page
    .getByRole("status")
    .filter({ hasText: /was requested/ })
    .waitFor();
  const sent = calls.find(
    (c) => c.path === "/remote/requests" && c.method === "POST",
  );
  assert.equal(JSON.parse(sent.body).breakGlass, false);
  assert.equal(JSON.parse(sent.body).connectionId, "c1");

  // Break-glass asks for a longer reason.
  await page
    .getByRole("button", { name: "More actions for Payments shell" })
    .click();
  await page
    .getByRole("menuitem", { name: "Break Glass", exact: true })
    .click();
  await dialog.waitFor();
  await dialog.getByLabel("Reason").fill("too short");
  await dialog.getByRole("button", { name: "Break Glass" }).click();
  // The form holds it back: no break-glass is asked for.
  assert.equal(
    await dialog.getByLabel("Reason").evaluate((e) => e.validity.valid),
    false,
  );
  assert.ok(
    !calls.some(
      (c) => c.method === "POST" && JSON.parse(c.body || "{}").breakGlass,
    ),
  );
  await shot(page, "break-glass-1440.png");
  await dialog.getByRole("button", { name: "Cancel" }).click();

  await open(page, errors, "#Access%20requests", "Access Requests");
  await page.locator("tbody tr").first().waitFor();
  assert.ok(
    await page
      .getByRole("button", { name: /End Access/ })
      .first()
      .isVisible(),
  );
  // Policies and reviews are for administrators: not in the menu.
  assert.equal(
    await page.getByRole("link", { name: "Access Policies" }).count(),
    0,
  );
  assert.equal(
    await page.getByRole("link", { name: "Access Reviews" }).count(),
    0,
  );
  assert.deepEqual(errors, []);
  await context.close();
}

// An administrator.
{
  const { context, page, errors } = await session("admin");
  await open(page, errors, "#Access%20policies", "Access Policies");
  await page.locator("tbody tr").first().waitFor();
  assert.ok(await page.getByText("Payments Hours").isVisible());
  assert.ok(await page.getByText("Approval Required").first().isVisible());
  await shot(page, "access-policies-1440.png");
  await page.getByRole("button", { name: "New Policy" }).click();
  await page.getByRole("dialog").waitFor();
  await shot(page, "access-policy-editor-1440.png");
  await page.getByRole("button", { name: "Cancel" }).click();
  await page.getByRole("button", { name: "Access Settings" }).click();
  await page.getByRole("dialog").waitFor();
  await shot(page, "access-settings-1440.png");
  await page.getByRole("button", { name: "Cancel" }).click();

  await open(page, errors, "#Access%20requests", "Access Requests");
  await page.locator("tbody tr").first().waitFor();
  await page.getByRole("button", { name: "Everyone", exact: true }).click();
  await page
    .getByRole("button", {
      name: "Review lee's break-glass use on Payments shell",
    })
    .waitFor();
  await shot(page, "access-requests-1440.png");

  await open(page, errors, "#Access%20reviews", "Access Reviews");
  await page.locator("tbody tr").first().waitFor();
  assert.ok(
    await page
      .getByRole("button", { name: "Keep Operators's access to Payments" })
      .isVisible(),
  );
  await shot(page, "access-reviews-1440.png");

  // 390px: nothing wider than the screen.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.reload();
  for (const [hash, heading, name] of [
    ["#Access%20policies", "Access Policies", "access-policies-390.png"],
    ["#Access%20requests", "Access Requests", "access-requests-390.png"],
    ["#Access%20reviews", "Access Reviews", "access-reviews-390.png"],
    [
      "#Remote%20connections",
      "Remote Connections",
      "remote-connections-390.png",
    ],
  ]) {
    await open(page, errors, hash, heading);
    await page.locator("tbody tr").first().waitFor();
    assert.ok(await fits(page), heading + " fits a 390px screen");
    await shot(page, name);
  }
  await open(page, errors, "#Access%20policies", "Access Policies");
  await page.getByRole("button", { name: "New Policy" }).click();
  await page.getByRole("dialog").waitFor();
  await shot(page, "access-policy-editor-390.png");
  assert.deepEqual(errors, []);
  await context.close();
}

await browser.close();
console.log("Remote access policies and requests: all checks passed");
