// Remote Access's Remote Connections page in a real browser against the
// built app (npm run build), with Core's API mocked: the catalogue, its
// folders, favourites, search and tags, launching (the request names the
// connection and its own server), the link that opens a connection, what
// a person without the manage right sees, and a 390px screen.
//
//   node tests/remote-access.mjs [dist]
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};

const env = (n, id) => ({
  id: "server:" + id,
  source: "inventory",
  name: n,
  folderId: "servers",
  protocol: "ssh",
  environmentId: id,
  environment: n,
  port: 22,
  tags: [],
  favourite: false,
  launchable: true,
});
function catalogue(manage) {
  return {
    manage,
    folders: [
      { id: "servers", name: "Servers", automatic: true },
      { id: "f1", name: "Production" },
      { id: "f2", name: "Databases", parentId: "f1" },
    ],
    connections: [
      env("edge-01", "e1"),
      env("build-02", "e2"),
      {
        ...env("x", "e1"),
        id: "c1",
        source: "saved",
        name: "Deploy shell",
        folderId: "f1",
        login: "deploy",
        tags: ["prod"],
      },
      {
        ...env("x", "e2"),
        id: "c2",
        source: "saved",
        name: "Reporting replica",
        environment: "build-02",
        folderId: "f2",
        protocol: "vnc",
        host: "10.20.0.40",
        port: 5900,
        tags: ["eu"],
        launchable: false,
        reason: "VNC connections launch in a later version",
      },
    ],
  };
}

// WMI_BROWSER_EXECUTABLE (or WMI_BROWSER) picks the browser; default Edge.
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
  const favourites = new Set();
  const context = await browser.newContext({
    viewport: { width: 1280, height: 900 },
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
    let body = [];
    if (p === "/me")
      body = { id: "u1", username: "pat", role, displayName: "Pat" };
    else if (p === "/events") return route.abort();
    // No tenancy: the platform view.
    else if (p === "/tenancy/me") return route.fulfill({ status: 404 });
    else if (p === "/auth/status") body = { setupRequired: false };
    else if (p === "/settings")
      body = { instanceName: "WeManageIt", refreshSeconds: 60 };
    else if (p === "/remote/connections") {
      body = catalogue(role === "admin");
      for (const c of body.connections) c.favourite = favourites.has(c.id);
    } else if (p.endsWith("/favourite")) {
      const id = decodeURIComponent(p.split("/")[3]);
      if (req.method() === "PUT") favourites.add(id);
      else favourites.delete(id);
      return route.fulfill({ status: 204 });
    } else if (p === "/terminals" && req.method() === "POST")
      return route.fulfill({
        status: 201,
        contentType: "application/json",
        body: JSON.stringify({ id: "t1", name: "edge-01" }),
      });
    else if (p !== "/remote/connections")
      // Everything else the shell asks for is absent here.
      return route.fulfill({ status: 404, body: "{}" });
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify(body),
    });
  });
  const page = await context.newPage();
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  return { context, page, calls, errors };
}

// An administrator: folders, favourites, search, launching.
{
  const { context, page, calls, errors } = await session("admin");
  await page.goto("http://wmi.test/#Remote%20connections");
  await page
    .getByRole("heading", { name: "Remote Connections" })
    .waitFor({ timeout: 15000 })
    .catch(async (e) => {
      console.error(
        errors,
        (await page.locator("body").innerText()).slice(0, 800),
      );
      console.error(
        calls
          .filter((c) => c.path === "/client-errors")
          .map((c) => c.body)
          .join("\n")
          .slice(0, 1500),
      );
      throw e;
    });
  for (const name of ["Connect Access", "New Folder", "New Connection"])
    assert.ok(await page.getByRole("button", { name }).first().isVisible());
  const rows = page.locator(".remote-table tbody tr");
  assert.equal(await rows.count(), 4);

  // A folder holds the folders below it.
  await page.getByRole("button", { name: /^Production/ }).click();
  assert.equal(await rows.count(), 2);
  await page.getByRole("button", { name: /^All Connections/ }).click();

  // Search and tags.
  const search = page.getByPlaceholder("Search by name, Server, host or tag");
  await search.fill("10.20");
  assert.equal(await rows.count(), 1);
  await search.fill("");
  await page
    .getByRole("combobox")
    .filter({ hasText: "All Tags" })
    .selectOption("prod");
  assert.equal(await rows.count(), 1);
  await page.getByRole("combobox").filter({ hasText: "prod" }).selectOption("");

  // A favourite is a toggle with its state in words, not only colour.
  const star = page.getByRole("button", { name: "Add edge-01 to Favourites" });
  assert.equal(await star.getAttribute("aria-pressed"), "false");
  await star.click();
  const on = page.getByRole("button", {
    name: "Remove edge-01 from Favourites",
  });
  await on.waitFor();
  assert.equal(await on.getAttribute("aria-pressed"), "true");
  await page.getByRole("button", { name: /^Favourites/ }).click();
  assert.equal(await rows.count(), 1);
  await page.getByRole("button", { name: /^All Connections/ }).click();

  // A catalogue-only protocol says why and has no Open.
  assert.equal(
    await page.getByRole("button", { name: "Open Reporting replica" }).count(),
    0,
  );
  assert.ok(
    await page
      .getByText("VNC connections launch in a later version")
      .isVisible(),
  );

  // Open asks for a Server terminal on the connection's own server.
  await page.getByRole("button", { name: "Open edge-01" }).click();
  await page.getByRole("region", { name: "Split view" }).waitFor();
  const launch = calls.find(
    (c) => c.method === "POST" && c.path === "/terminals",
  );
  assert.deepEqual(JSON.parse(launch.body), {
    connectionId: "server:e1",
    environmentId: "e1",
    target: "server",
  });
  assert.ok(
    await page.getByRole("button", { name: "End Session" }).isVisible(),
  );
  assert.deepEqual(errors, []);
  await context.close();
}

// Someone who may launch but not manage, opening a link with open=1.
{
  const { context, page, calls } = await session("operator");
  // A link from elsewhere starts nothing: it names the target and asks.
  await page.goto("http://wmi.test/#Remote%20connections?connection=c1&open=1");
  const ask = page.getByRole("alertdialog");
  await ask.waitFor();
  assert.match(await ask.innerText(), /opens a terminal on/);
  const launches = () =>
    calls.filter((c) => c.method === "POST" && c.path === "/terminals");
  assert.equal(launches().length, 0, "the link launched without asking");
  await ask.getByRole("button", { name: "Open Connection" }).click();
  await page.getByRole("region", { name: "Split view" }).waitFor();
  assert.equal(JSON.parse(launches()[0].body).connectionId, "c1");
  // This app's own Open in New Tab hands a single-use token over and the
  // new tab starts at once.
  const token = await page.evaluate(() => {
    const t = "0123abcd-0000-4000-8000-00000000c0de";
    localStorage.setItem(
      "wmi.remote.handoff." + t,
      JSON.stringify({ id: "c1", at: Date.now() }),
    );
    return t;
  });
  const tab = await context.newPage();
  await tab.goto(
    "http://wmi.test/#Remote%20connections?connection=c1&open=1&handoff=" +
      token,
  );
  await tab.getByRole("region", { name: "Split view" }).waitFor();
  assert.equal(await tab.getByRole("alertdialog").count(), 0);
  assert.equal(launches().length, 2);
  assert.equal(
    await tab.evaluate(
      (t) => localStorage.getItem("wmi.remote.handoff." + t),
      token,
    ),
    null,
    "the token is used up",
  );
  await tab.close();
  for (const name of ["Connect Access", "New Folder", "New Connection"])
    assert.equal(await page.getByRole("button", { name }).count(), 0);

  // 390px: nothing wider than the screen.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForTimeout(300);
  const wide = await page.evaluate(
    () => document.documentElement.scrollWidth > window.innerWidth + 1,
  );
  assert.equal(wide, false, "the page fits a 390px screen");
  await context.close();
}

await browser.close();
console.log("remote-access: ok");
