import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import fs from "node:fs";
import https from "node:https";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. Optional executable mode starts the server itself.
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
    server.on("error", (error) => {
      clearTimeout(timeout);
      reject(error);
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1100 },
  acceptDownloads: true,
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data, ctx = context) {
  const r = await ctx.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), body: await r.json() };
}
async function api(route, method = "GET", data) {
  const r = await request(route, method, data);
  assert.ok(
    r.status < 300,
    `${method} ${route}: ${r.status} ${JSON.stringify(r.body)}`,
  );
  return r.body;
}
const navigation = (p = page) =>
  p.getByRole("navigation", { name: "Main navigation", exact: true });
const certificate = fs.readFileSync(process.env.WMI_FIXTURE_CERT, "utf8"),
  key = fs.readFileSync(process.env.WMI_FIXTURE_KEY, "utf8");
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  res.setHeader("Content-Type", "application/json");
  const route = req.url.split("?")[0].replace(/^\/v1\.\d+/, "");
  if (req.method !== "GET") {
    res.writeHead(405);
    res.end("{}");
  } else if (route === "/version")
    res.end(
      JSON.stringify({
        ApiVersion: "1.47",
        Version: "27.3.1",
        Platform: { Name: "Docker Engine - Community" },
      }),
    );
  else if (route === "/info")
    res.end(
      JSON.stringify({
        Name: "fixture-node-01",
        OperatingSystem: "Ubuntu 24.04.1 LTS",
        OSType: "linux",
        KernelVersion: "6.8.0-45-generic",
        Architecture: "x86_64",
        NCPU: 16,
        MemTotal: 68719476736,
        ServerVersion: "27.3.1",
        Driver: "overlay2",
        DriverStatus: [["Backing Filesystem", "extfs"]],
        LoggingDriver: "json-file",
        CgroupDriver: "systemd",
        CgroupVersion: "2",
        DockerRootDir: "/var/lib/docker",
        DefaultRuntime: "runc",
        Runtimes: { runc: {}, "io.containerd.runc.v2": {} },
        SecurityOptions: ["name=apparmor", "name=seccomp,profile=builtin"],
        Containers: 12,
        Images: 30,
        Plugins: {
          Volume: ["local"],
          Network: ["bridge", "host", "ipvlan", "macvlan", "null", "overlay"],
          Log: ["json-file", "journald", "syslog"],
        },
      }),
    );
  else if (route === "/plugins")
    res.end(
      JSON.stringify([
        {
          Name: "vieux/sshfs:latest",
          Enabled: true,
          Config: { Interface: { Types: ["docker.volumedriver/1.0"] } },
        },
      ]),
    );
  else {
    res.writeHead(404);
    res.end('{"message":"not found"}');
  }
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

// Agent-managed host features are UI fixtures: Playwright stands in for an
// agent-backed environment. Core/agent behaviour is covered by Go tests.
const listings = {
  "/": [
    { name: "etc", type: "directory", size: 4096, mode: "drwxr-xr-x" },
    { name: "root", type: "directory", size: 4096, mode: "drwx------" },
    {
      name: "vmlinuz",
      type: "symlink",
      size: 30,
      mode: "Lrwxrwxrwx",
      target: "boot/vmlinuz-6.8.0-45-generic",
    },
    { name: "motd", type: "file", size: 12, mode: "-rw-r--r--" },
  ],
  "/etc": [{ name: "hostname", type: "file", size: 16, mode: "-rw-r--r--" }],
};
let hostEnabled = false;
const hostRequests = [];
async function mockAgentHost(target) {
  await target.route(
    /\/api\/environments\/[^/]+\/host(\/.*)?(\?.*)?$/,
    async (route) => {
      const url = new URL(route.request().url());
      const suffix = url.pathname.replace(/^.*\/host/, "");
      const json = (body, status = 200) =>
        route.fulfill({
          status,
          contentType: "application/json",
          body: JSON.stringify(body),
        });
      if (suffix === "") {
        const response = await route.fetch();
        const details = await response.json();
        if (response.status() === 200)
          details.management = {
            enabled: hostEnabled,
            available: true,
            reason: "",
          };
        return json(details, response.status());
      }
      // The Files tab reads Allow File Changes, and polls; neither is logged.
      if (suffix === "/files/settings")
        return json({
          hostManagement: hostEnabled,
          allowChanges: false,
          updatedBy: "",
        });
      hostRequests.push(route.request().method() + " " + suffix + url.search);
      if (suffix === "/settings") {
        hostEnabled = JSON.parse(route.request().postData()).enabled;
        return json({ enabled: hostEnabled });
      }
      if (!hostEnabled)
        return json(
          { error: "Host management is disabled for this environment" },
          403,
        );
      const p = url.searchParams.get("path") || "/";
      if (suffix === "/files") {
        if (p === "/root")
          return json({ error: "The agent cannot read this path" }, 403);
        return json({
          path: p,
          truncated: false,
          entries: (listings[p] || []).map((e) => ({
            ...e,
            modified: "2026-10-01T12:00:00Z",
          })),
        });
      }
      // Downloads stream from /files/download as a plain link.
      if (suffix === "/files/download")
        return route.fulfill({
          status: 200,
          contentType: "application/octet-stream",
          headers: {
            "Content-Disposition": `attachment; filename="${p.split("/").pop()}"`,
          },
          body: "Hello, host\n",
        });
      if (suffix === "/files/content")
        return json({
          path: p,
          name: p.split("/").pop(),
          size: 12,
          modified: "2026-10-01T12:00:00Z",
          content: Buffer.from("Hello, host\n").toString("base64"),
        });
      if (suffix === "/devices")
        return json([
          {
            address: "0000:01:00.0",
            class: "030000",
            className: "Display controller",
            vendorId: "10de",
            deviceId: "2684",
            vendorName: "NVIDIA Corporation",
            deviceName: "AD102 [GeForce RTX 4090]",
            driver: "nvidia",
          },
          {
            address: "0000:00:1f.6",
            class: "020000",
            className: "Network controller",
            vendorId: "8086",
            deviceId: "15fa",
            vendorName: "",
            deviceName: "",
            driver: "e1000e",
          },
        ]);
      if (suffix === "/disks")
        return json([
          {
            name: "nvme0n1",
            path: "/dev/nvme0n1",
            sizeBytes: 2000398934016,
            model: "WD_BLACK SN850X 2000GB",
            vendor: "",
            serial: "23221X800123",
            transport: "nvme",
            rotational: false,
            removable: false,
            partitions: [
              { name: "nvme0n1p1", sizeBytes: 1127219200 },
              { name: "nvme0n1p2", sizeBytes: 1999269691392 },
            ],
          },
          {
            name: "sda",
            path: "/dev/sda",
            sizeBytes: 8001563222016,
            model: "ST8000VN004",
            vendor: "ATA",
            serial: "",
            transport: "ata",
            rotational: true,
            removable: false,
            partitions: [],
          },
        ]);
      return json({ error: "Route not found" }, 404);
    },
  );
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("hosts-browser-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-hosts-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  const environment = await api("/environments", "POST", {
    name: "Direct fixture",
    endpoint: `https://127.0.0.1:${engine.address().port}`,
    tags: ["lab"],
    tls: { ca: certificate, certificate, key },
  });
  await api("/users", "POST", {
    username: "hosts-browser-viewer",
    password: "browser-hosts-viewer-2026",
    role: "viewer",
  });
  await page.reload();
  await openPage(page, "Hosts");

  // Real Core details from a Docker API fixture over mutual TLS.
  const facts = page.getByRole("region", { name: "Host details" });
  for (const text of [
    "fixture-node-01",
    "Ubuntu 24.04.1 LTS",
    "6.8.0-45-generic",
    "x86_64",
    "64.0 GiB",
    "Docker Engine - Community 27.3.1",
    "overlay2",
    "json-file",
    "systemd · v2",
    "/var/lib/docker",
  ])
    await expect(facts.getByText(text, { exact: true })).toBeVisible();
  await expect(page.getByText("vieux/sshfs:latest")).toBeVisible();
  await expect(page.getByText("macvlan", { exact: true })).toBeVisible();
  await expect(
    page.getByText("io.containerd.runc.v2", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("12 containers · 30 images")).toBeVisible();
  await expect(
    page.getByText(
      "Host browsing, devices and disks require an agent-managed server.",
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Enable", exact: true }),
  ).toHaveCount(0);
  let rejected = await request(
    "/environments/" + environment.id + "/host/settings",
    "PUT",
    { enabled: true },
  );
  assert.equal(rejected.status, 400);
  rejected = await request(
    "/environments/" + environment.id + "/host/files?path=/",
  );
  assert.equal(rejected.status, 400);

  // Agent-backed host management (UI fixture).
  await mockAgentHost(page);
  await page
    .getByRole("button", { name: "Refresh host details", exact: true })
    .click();
  await page.getByRole("button", { name: "Enable", exact: true }).click();
  const dialog = page.locator("dialog", { hasText: "Enable host management?" });
  await expect(dialog).toContainText("can contain credentials");
  await dialog
    .getByRole("button", { name: "Enable Host Management", exact: true })
    .click();
  await expect(page.getByRole("tab", { name: "Files" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(page.locator(".file-crumbs [aria-current]")).toHaveText("/");
  await expect(page.getByText("→ boot/vmlinuz-6.8.0-45-generic")).toBeVisible();
  await page.getByRole("button", { name: "etc", exact: true }).click();
  await expect(page.locator(".file-crumbs [aria-current]")).toHaveText("etc");
  await expect(page.getByText("hostname", { exact: true })).toBeVisible();
  await page
    .locator(".file-crumbs")
    .getByRole("button", { name: "/", exact: true })
    .click();
  await expect(page.locator(".file-crumbs [aria-current]")).toHaveText("/");
  const downloadEvent = page.waitForEvent("download");
  await page
    .getByRole("button", { name: "Download motd", exact: true })
    .click();
  const download = await downloadEvent;
  assert.equal(download.suggestedFilename(), "motd");
  assert.equal(fs.readFileSync(await download.path(), "utf8"), "Hello, host\n");
  await page.getByRole("button", { name: "root", exact: true }).click();
  await expect(page.getByRole("alert")).toHaveText(
    "The agent cannot read this path",
  );
  await page
    .locator(".file-crumbs")
    .getByRole("button", { name: "/", exact: true })
    .click();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await page.getByRole("tab", { name: "PCI devices" }).click();
  await expect(page.getByText("AD102 [GeForce RTX 4090]")).toBeVisible();
  await expect(page.getByText("Device 15fa")).toBeVisible();
  await page.getByRole("tab", { name: "Physical disks" }).click();
  await expect(page.getByText("/dev/nvme0n1")).toBeVisible();
  await expect(page.getByText("SSD · NVME")).toBeVisible();
  await expect(page.getByText("HDD · ATA")).toBeVisible();
  await expect(
    page.getByText("nvme0n1p1 (1.0 GiB), nvme0n1p2 (1.8 TiB)"),
  ).toBeVisible();
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "hosts.png"),
      fullPage: true,
    });
  await page.getByRole("tab", { name: "Files" }).click();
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
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "hosts-mobile.png"),
      fullPage: true,
    });
  await page.setViewportSize({ width: 1440, height: 1100 });
  await page.getByRole("button", { name: "Disable", exact: true }).click();
  await expect(page.getByRole("tab")).toHaveCount(0);
  assert.deepEqual(hostRequests, [
    "PUT /settings",
    // The Server page reads its OS updates once host management is on.
    "GET /updates",
    "GET /files?path=%2F",
    "GET /files?path=%2Fetc",
    "GET /files?path=%2F",
    "GET /files/download?path=%2Fmotd",
    "GET /files?path=%2Froot",
    "GET /files?path=%2F",
    "GET /devices",
    "GET /disks",
    "GET /files?path=%2F",
    "PUT /settings",
  ]);

  // Viewers see engine details but no host-management controls; Core refuses access.
  const viewerContext = await browser.newContext({
    viewport: { width: 1440, height: 1100 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer.getByLabel(fieldLabel("Username")).fill("hosts-browser-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-hosts-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await openPage(viewer, "Hosts");
  await expect(
    viewer.getByText("fixture-node-01", { exact: true }),
  ).toBeVisible();
  await expect(
    viewer.getByRole("heading", { name: "Host management" }),
  ).toHaveCount(0);
  for (const [route, method, data] of [
    ["/host/settings", "PUT", { enabled: false }],
    ["/host/files?path=/", "GET"],
    ["/host/devices", "GET"],
  ])
    assert.equal(
      (
        await request(
          "/environments/" + environment.id + route,
          method,
          data,
          viewerContext,
        )
      ).status,
      403,
    );
  await viewerContext.close();
  assert.deepEqual(errors, []);
  console.log(
    "Host browser checks passed: engine details from a Docker API fixture, direct-connection restrictions, enable confirmation, filesystem navigation/download/errors, PCI devices, disks, disable, viewer restrictions and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
  await new Promise((resolve) => engine.close(resolve));
}
