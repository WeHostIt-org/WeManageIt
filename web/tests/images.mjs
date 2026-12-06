import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Use a fresh dedicated database/workspace. Optional executable mode starts
// the server itself. WMI_FIXTURE_CERT/KEY serve both fixtures over HTTPS.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: process.env,
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      30000,
    );
    server.on("exit", (code) => {
      clearTimeout(timeout);
      reject(new Error(`Server exited ${code}`));
    });
    server.stderr.on("data", (data) => {
      output += data;
      const match = output.match(
        /setup token \(required only once\): ([a-f0-9]+)/,
      );
      if (match && output.includes("listening")) {
        clearTimeout(timeout);
        resolve(match[1]);
      }
    });
  });
}
if (!token) throw new Error("Set WMI_SETUP_TOKEN or WMI_SERVER_EXECUTABLE");
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");

// Registry fixture (Basic authentication): tag 1.0 is current, 2.0 moved on.
const digest1 = "sha256:" + "1".repeat(64),
  digest2 = "sha256:" + "2".repeat(64);
const registry = https.createServer({ key, cert: certificate }, (req, res) => {
  const [user, pass] = Buffer.from(
    (req.headers.authorization || "").replace(/^Basic /, ""),
    "base64",
  )
    .toString()
    .split(":");
  if (user !== "robot" || pass !== "s3cret") {
    res.setHeader("WWW-Authenticate", 'Basic realm="fixture"');
    res.writeHead(401);
    res.end();
    return;
  }
  const digests = {
    "/v2/team/app/manifests/1.0": digest1,
    "/v2/team/app/manifests/2.0": digest2,
  };
  const digest = digests[req.url.split("?")[0]];
  if (digest) res.setHeader("Docker-Content-Digest", digest);
  res.writeHead(digest ? 200 : 404);
  res.end();
});
await new Promise((resolve) => registry.listen(0, "127.0.0.1", resolve));
const host = `127.0.0.1:${registry.address().port}`;

// Engine fixture: three images, one used by two containers.
const inUse = "a".repeat(64),
  local = "b".repeat(64),
  dangling = "c".repeat(64);
const calls = [];
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const url = new URL(req.url, "https://engine");
  const route = url.pathname.replace(/^\/v1\.\d+/, "");
  const send = (status, body) => {
    res.writeHead(status);
    res.end(typeof body === "string" ? body : JSON.stringify(body));
  };
  if (route === "/version") return send(200, { ApiVersion: "1.47" });
  if (route === "/info")
    return send(200, {
      Name: "images-fixture",
      ServerVersion: "27.1",
      OperatingSystem: "Linux fixture",
      NCPU: 2,
      MemTotal: 4294967296,
      Containers: 2,
      ContainersRunning: 2,
    });
  if (route === "/images/json")
    return send(200, [
      {
        Id: "sha256:" + inUse,
        RepoTags: [`${host}/team/app:1.0`, `${host}/team/app:2.0`],
        RepoDigests: [`${host}/team/app@${digest1}`],
        Created: 1700000000,
        Size: 52428800,
      },
      {
        Id: "sha256:" + local,
        RepoTags: ["local-build:dev"],
        RepoDigests: [],
        Created: 1800000000,
        Size: 2048,
      },
      {
        Id: "sha256:" + dangling,
        RepoTags: ["<none>:<none>"],
        RepoDigests: ["<none>@<none>"],
        Created: 1600000000,
        Size: 1572864,
      },
    ]);
  if (route === "/containers/json")
    return send(200, [
      {
        Id: "x".repeat(64),
        Names: ["/app-1"],
        Image: `${host}/team/app:1.0`,
        ImageID: "sha256:" + inUse,
        State: "running",
        Status: "Up",
        Ports: [],
        Labels: {},
      },
      {
        Id: "y".repeat(64),
        Names: ["/app-2"],
        Image: `${host}/team/app:1.0`,
        ImageID: "sha256:" + inUse,
        State: "running",
        Status: "Up",
        Ports: [],
        Labels: {},
      },
    ]);
  if (route === `/images/sha256:${inUse}/json`)
    return send(200, {
      Id: "sha256:" + inUse,
      RepoTags: [`${host}/team/app:1.0`, `${host}/team/app:2.0`],
      Config: { Env: ["BUILD=1"] },
    });
  if (route === `/images/sha256:${inUse}/history`)
    return send(200, [
      {
        Id: "sha256:top",
        Created: 1700000000,
        CreatedBy: '/bin/sh -c #(nop)  CMD ["nginx"]',
        Size: 0,
        Tags: [`${host}/team/app:1.0`],
        Comment: "",
      },
      {
        Id: "<missing>",
        Created: 1690000000,
        CreatedBy: "ADD rootfs.tar /",
        Size: 52428800,
        Tags: null,
        Comment: "",
      },
    ]);
  if (req.method === "DELETE" && route.startsWith("/images/")) {
    calls.push("delete " + route.slice(8) + "?" + url.searchParams);
    if (route.includes(inUse) && url.searchParams.get("force") !== "true")
      return send(409, {
        message:
          "conflict: unable to delete image (must be forced) - image is being used by running container app-1",
      });
    return send(200, [{ Untagged: route.slice(8) }]);
  }
  if (req.method === "POST" && route === "/images/prune") {
    calls.push("prune " + url.searchParams.get("filters"));
    return send(200, {
      ImagesDeleted: [{ Deleted: "sha256:" + dangling }],
      SpaceReclaimed: 1572864,
    });
  }
  if (req.method === "POST" && route === "/images/create") {
    calls.push(
      "pull " +
        url.searchParams.get("fromImage") +
        " auth=" +
        Boolean(req.headers["x-registry-auth"]),
    );
    return send(200, '{"status":"Downloaded newer image"}\n');
  }
  send(404, { message: "not found" });
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const errors = [];
async function signIn(username, password) {
  const context = await browser.newContext({
    viewport: { width: 1440, height: 1000 },
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto(base);
  await page.getByLabel(fieldLabel("Username")).fill(username);
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await page.getByRole("button", { name: "Sign In", exact: true }).click();
  await navigation(page).waitFor();
  return { context, page };
}
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data, ctx = context) {
  const r = await ctx.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), text: await r.text() };
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("images-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-images-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  for (const [path, body] of [
    [
      "/environments",
      {
        name: "Images fixture",
        endpoint: `https://127.0.0.1:${engine.address().port}`,
        tags: [],
        tls: { ca: certificate, certificate, key },
      },
    ],
    [
      "/registries",
      {
        name: "Fixture registry",
        provider: "custom",
        address: host,
        username: "robot",
        secret: "s3cret",
        ca: certificate,
      },
    ],
  ])
    assert.equal((await request(path, "POST", body)).status, 200);
  for (const role of ["operator", "viewer"])
    assert.equal(
      (
        await request("/users", "POST", {
          username: "images-" + role,
          password: "browser-images-" + role + "-2026",
          role,
        })
      ).status,
      201,
    );
  await page.reload();
  await navigation()
    .getByRole("button", { name: "Images", exact: true })
    .click();
  const table = page.getByRole("table", { name: "Images" });
  await expect(table.locator("tbody tr")).toHaveCount(3);
  await expect(page.getByRole("status").first()).toContainText(
    "3 images · 51.5 MiB · 1.5 MiB not used by any container",
  );
  await expect(table).toContainText("2 containers");
  await expect(table).toContainText("Untagged");

  // Filters and search.
  await page.getByLabel("Image filter").selectOption("dangling");
  await expect(table.locator("tbody tr")).toHaveCount(1);
  await page.getByLabel("Image filter").selectOption("all");
  await page.getByLabel("Search images").fill("local-build");
  await expect(table.locator("tbody tr")).toHaveCount(1);
  await page.getByLabel("Search images").fill("");

  // Update check against the registry, then pull the newer tag.
  await page.getByRole("button", { name: "Check for updates" }).click();
  await expect(table).toContainText("Up to date");
  await expect(table).toContainText("Update available");
  await expect(table).toContainText("Local only");
  await expect(page.getByRole("status").first()).toContainText(
    "1 update available",
  );
  await page.getByLabel("Image filter").selectOption("updates");
  await expect(table.locator("tbody tr")).toHaveCount(1);
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "images.png"),
    });
  await page.getByRole("button", { name: "Pull update" }).click();
  const pullDialog = page.locator("dialog", { hasText: "Pull an image" });
  await expect(pullDialog.getByLabel("Image reference")).toHaveValue(
    `${host}/team/app:2.0`,
  );
  await pullDialog.getByRole("button", { name: "Pull image" }).click();
  const progress = page.locator("dialog", { hasText: "Execution progress" });
  await expect(progress).toContainText(
    "Using credentials from registry Fixture registry",
    { timeout: 30000 },
  );
  await expect(progress).toContainText(/succeeded/i, { timeout: 30000 });
  await progress.getByRole("button", { name: "Close dialog" }).click();
  await page.getByLabel("Image filter").selectOption("all");

  // Layers and inspection.
  const appRow = table.locator("tbody tr", { hasText: "team/app:1.0" });
  await appRow.getByRole("button", { name: "View image layers" }).click();
  const layers = page.getByRole("table", { name: "Image layers" });
  await expect(layers).toContainText("ADD rootfs.tar /");
  await expect(layers).toContainText("50.0 MiB");
  await page.getByRole("button", { name: "Close dialog" }).click();
  await appRow.getByRole("button", { name: "Inspect image" }).click();
  await expect(page.locator("dialog pre")).toContainText("BUILD=1");
  await page.getByRole("button", { name: "Close dialog" }).click();

  // Removal: refused while in use, then untag one tag with force.
  await appRow.getByRole("button", { name: "Remove image" }).click();
  const removeDialog = page.locator("dialog", { hasText: "Remove " });
  await expect(removeDialog).toContainText("2 containers use this image");
  await removeDialog.getByRole("button", { name: "Remove image" }).click();
  await expect(removeDialog.getByRole("alert")).toContainText("being used");
  await removeDialog
    .getByLabel(fieldLabel("Remove"))
    .selectOption(`${host}/team/app:2.0`);
  await removeDialog.getByLabel("Force removal").check();
  await removeDialog.getByRole("button", { name: "Remove image" }).click();
  await expect(removeDialog).toHaveCount(0);

  // Prune every unused image as an execution.
  await page.getByRole("button", { name: "Prune" }).click();
  const pruneDialog = page.locator("dialog", { hasText: "Prune images" });
  await pruneDialog.getByLabel("Every image no container uses").check();
  await pruneDialog.getByRole("button", { name: "Prune" }).click();
  await expect(progress).toContainText("Reclaimed 1.5 MiB", { timeout: 30000 });
  await progress.getByRole("button", { name: "Close dialog" }).click();
  assert.deepEqual(calls, [
    `pull ${host}/team/app:2.0 auth=true`,
    `delete sha256:${inUse}?force=false&noprune=false`,
    `delete ${host}/team/app:2.0?force=true&noprune=false`,
    'prune {"dangling":["false"]}',
  ]);

  // Operators check for updates; viewers only browse.
  const operator = await signIn(
    "images-operator",
    "browser-images-operator-2026",
  );
  await navigation(operator.page)
    .getByRole("button", { name: "Images", exact: true })
    .click();
  await expect(
    operator.page.getByRole("button", { name: "Check for updates" }),
  ).toBeVisible();
  await expect(
    operator.page.getByRole("button", { name: "Prune" }),
  ).toHaveCount(0);
  await expect(
    operator.page.getByRole("button", { name: "Remove image" }),
  ).toHaveCount(0);
  await operator.context.close();
  const viewer = await signIn("images-viewer", "browser-images-viewer-2026");
  await navigation(viewer.page)
    .getByRole("button", { name: "Images", exact: true })
    .click();
  await expect(
    viewer.page.getByRole("table", { name: "Images" }).locator("tbody tr"),
  ).toHaveCount(3);
  await expect(
    viewer.page.getByRole("button", { name: "Check for updates" }),
  ).toHaveCount(0);
  const envs = JSON.parse((await request("/environments")).text);
  assert.equal(
    (
      await request(
        `/environments/${envs[0].id}/images/updates`,
        "POST",
        undefined,
        viewer.context,
      )
    ).status,
    403,
  );
  await viewer.context.close();

  // Mobile layout.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForFunction(
    () => document.querySelector(".sidebar").getBoundingClientRect().right <= 1,
  );
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "images-mobile.png"),
      fullPage: true,
    });
  assert.deepEqual(errors, []);
  console.log(
    "Image browser checks passed: listing with usage and sizes, filters and search, registry update check with stored credentials, pulling an update, layers, inspection, removal refused while in use then forced untag, pruning unused images as an execution, operator and viewer restrictions, and mobile layout.",
  );
} finally {
  await browser.close();
  engine.close();
  registry.close();
  server?.kill();
}
