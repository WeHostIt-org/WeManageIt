import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. WMI_FIXTURE_CERT/KEY serve a fake
// Docker engine over TLS that keeps volumes in memory. Host management needs
// an agent, so its two endpoints are answered in the browser instead.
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

const webID = "c".repeat(64);
const mountpoint = (name) => `/var/lib/docker/volumes/${name}/_data`;
const volumes = {
  data: {
    Name: "data",
    Driver: "local",
    Scope: "local",
    Mountpoint: mountpoint("data"),
    Labels: {},
    Options: {},
  },
  ["a".repeat(64)]: {
    Name: "a".repeat(64),
    Driver: "local",
    Scope: "local",
    Mountpoint: mountpoint("a".repeat(64)),
    Labels: { "com.docker.volume.anonymous": "" },
  },
};
const used = new Set(["data"]);
const requests = [];
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  let body = "";
  req.on("data", (d) => (body += d));
  req.on("end", () => {
    res.setHeader("Content-Type", "application/json");
    const url = new URL(req.url, "https://e");
    const route = url.pathname.replace(/^\/v1\.\d+/, "");
    const send = (status, value) => {
      res.writeHead(status);
      res.end(value === undefined ? "" : JSON.stringify(value));
    };
    requests.push(`${req.method} ${route}${url.search} ${body}`);
    const parts = route.split("/").filter(Boolean);
    if (route === "/version") return send(200, { ApiVersion: "1.47" });
    if (route === "/containers/json")
      return send(200, [
        {
          Id: webID,
          Names: ["/web"],
          Image: "nginx",
          State: "running",
          Status: "Up",
          Ports: [],
          Labels: {},
          Mounts: [
            {
              Type: "volume",
              Name: "data",
              Destination: "/var/lib/data",
              RW: true,
            },
          ],
        },
      ]);
    if (route === "/containers/web/json")
      return send(200, {
        Id: webID,
        Name: "/web",
        Config: { Image: "nginx", Env: [], Cmd: ["nginx"], Labels: {} },
        HostConfig: { NetworkMode: "bridge", Binds: ["data:/var/lib/data"] },
        Mounts: [
          {
            Type: "volume",
            Name: "data",
            Destination: "/var/lib/data",
            RW: true,
          },
        ],
        State: { Running: true },
        NetworkSettings: { Networks: { bridge: {} } },
      });
    if (route === "/volumes" && req.method === "GET")
      return send(200, { Volumes: Object.values(volumes), Warnings: null });
    if (route === "/system/df")
      return send(200, {
        Volumes: Object.keys(volumes).map((Name) => ({
          Name,
          UsageData: { Size: 3 * 1024 * 1024, RefCount: 1 },
        })),
      });
    if (route === "/volumes/create") {
      const input = JSON.parse(body);
      volumes[input.Name] = {
        Name: input.Name,
        Driver: input.Driver,
        Scope: "local",
        Mountpoint: mountpoint(input.Name),
        Options: input.DriverOpts,
        Labels: input.Labels,
        CreatedAt: "2026-10-08T10:00:00Z",
      };
      return send(201, volumes[input.Name]);
    }
    if (route === "/volumes/prune") {
      const all = (url.searchParams.get("filters") || "").includes("all");
      const removed = [];
      for (const [name, v] of Object.entries(volumes))
        if (
          !used.has(name) &&
          (all || "com.docker.volume.anonymous" in (v.Labels || {}))
        ) {
          removed.push(name);
          delete volumes[name];
        }
      return send(200, {
        VolumesDeleted: removed,
        SpaceReclaimed: 2048 * removed.length,
      });
    }
    if (parts[0] === "volumes" && parts.length === 2) {
      const v = volumes[parts[1]];
      if (!v) return send(404, { message: `get ${parts[1]}: no such volume` });
      if (req.method === "DELETE") {
        if (used.has(parts[1]))
          return send(409, {
            message: `remove ${parts[1]}: volume is in use - [${webID}]`,
          });
        delete volumes[parts[1]];
        return send(204);
      }
      return send(200, v);
    }
    send(404, { message: "not found" });
  });
});
await new Promise((resolve) => engine.listen(0, "127.0.0.1", resolve));

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const browsed = [];
await page.route(/\/api\/environments\/[^/]+\/host$/, (route) =>
  route.fulfill({
    json: {
      hostname: "fixture",
      management: { enabled: true, available: true, reason: "" },
    },
  }),
);
await page.route(/\/api\/environments\/[^/]+\/host\/files\?/, (route) => {
  const p = new URL(route.request().url()).searchParams.get("path");
  browsed.push(p);
  route.fulfill({
    json: p.endsWith("/_data")
      ? {
          path: p,
          truncated: false,
          entries: [
            {
              name: "uploads",
              type: "directory",
              size: 0,
              mode: "drwxr-xr-x",
              modified: "",
            },
            {
              name: "app.db",
              type: "file",
              size: 2048,
              mode: "-rw-r--r--",
              modified: "",
            },
          ],
        }
      : { path: p, truncated: false, entries: [] },
  });
});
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
  await page.getByLabel(fieldLabel("Username")).fill("volumes-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-volumes-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  for (const [route, body] of [
    [
      "/environments",
      {
        name: "engine",
        endpoint: `https://127.0.0.1:${engine.address().port}`,
        tags: [],
        tls: { ca: certificate, certificate, key },
      },
    ],
    [
      "/users",
      {
        username: "volumes-viewer",
        password: "browser-volumes-viewer-2026",
        role: "viewer",
      },
    ],
  ])
    assert.ok([200, 201].includes((await request(route, "POST", body)).status));
  await page.reload();

  await openPage(page, "Volumes");
  const table = page.getByRole("table", { name: "Volumes" });
  const data = table.getByRole("row", { name: /^data/ });
  await expect(data).toContainText("web");
  await expect(table.getByRole("row", { name: /anonymous/ })).toContainText(
    "Unused",
  );
  await page.getByRole("button", { name: "Measure sizes" }).click();
  await expect(data).toContainText("3.0 MiB");

  // Create, with a refused option line first.
  await page.getByRole("button", { name: "Create volume" }).first().click();
  const form = page.locator("dialog", { hasText: "Create volume" });
  await form.getByLabel("Volume name").fill("media");
  await form.getByLabel("Driver options").fill("type=nfs\nbroken");
  await form.getByRole("button", { name: "Create volume" }).first().click();
  await expect(form).toContainText("Write driver options as key=value");
  await form
    .getByLabel("Driver options")
    .fill("type=nfs\no=addr=10.0.0.5,rw\ndevice=:/exports/media");
  await form.getByLabel("Labels").fill("team=web");
  await form.getByRole("button", { name: "Create volume" }).first().click();
  await expect(form).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText("Volume media created.");
  const media = table.getByRole("row", { name: /^media/ });
  await expect(media).toContainText("Unused");
  assert.ok(
    requests.some(
      (r) =>
        r.includes("/volumes/create") &&
        r.includes('"o":"addr=10.0.0.5,rw"') &&
        r.includes('"team":"web"'),
    ),
  );

  // Details, and browsing the volume's files through host management.
  await media.getByRole("button", { name: "Details" }).click();
  const details = page.locator("dialog", { hasText: "Volume media" });
  await expect(details).toContainText("type=nfs");
  await expect(details).toContainText("No containers use this volume.");
  await details
    .getByRole("button", { name: "Browse files on the host" })
    .click();
  const files = details.getByRole("table", { name: "Host files" });
  await expect(files).toContainText("app.db");
  await expect(
    details.getByRole("button", { name: "Parent directory" }),
  ).toBeDisabled();
  await files.getByRole("button", { name: "uploads" }).click();
  await expect(details).toContainText("This directory is empty.");
  await details.getByRole("button", { name: "Parent directory" }).click();
  await expect(files).toContainText("app.db");
  assert.deepEqual(browsed, [
    mountpoint("media"),
    mountpoint("media") + "/uploads",
    mountpoint("media"),
  ]);
  await details.getByRole("button", { name: "Close dialog" }).click();

  // Attach to web: a replacement is queued with the new mount.
  await media.getByRole("button", { name: "Attach" }).click();
  const attach = page.locator("dialog", { hasText: "Attach media" });
  await expect(attach.getByLabel(fieldLabel("Container"))).toHaveValue("web");
  await attach.getByLabel("Path in the container").fill("/var/lib/data");
  await attach.getByLabel("Read-only").check();
  await attach.getByRole("button", { name: "Attach and replace" }).click();
  await expect(page.getByRole("alert")).toContainText(
    "already mounts something at /var/lib/data",
  );
  await attach.getByLabel("Path in the container").fill("/media");
  await attach.getByRole("button", { name: "Attach and replace" }).click();
  await expect(attach).toHaveCount(0);
  await expect(page.getByRole("status")).toContainText(
    "Replacing web to mount media at /media",
  );
  const jobs = JSON.parse((await request("/jobs")).text);
  assert.ok(
    (jobs.items ?? jobs).some(
      (j) => j.kind === "container.replace" && j.label.startsWith("web"),
    ),
  );

  // A volume in use cannot be removed; an unused one can.
  await data.getByRole("button", { name: /^More actions for / }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  const removeData = page.locator("dialog", {
    hasText: "Remove Volume “data”?",
  });
  await expect(removeData).toContainText("Used by web");
  await removeData.getByRole("button", { name: "Remove volume" }).click();
  await expect(page.getByRole("alert")).toContainText(
    "Remove the containers using this volume first",
  );
  await media.getByRole("button", { name: /^More actions for / }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .locator("dialog", { hasText: "Remove Volume “media”?" })
    .getByRole("button", { name: "Remove volume" })
    .click();
  await expect(page.getByRole("status")).toContainText("Removed media.");
  await expect(table).not.toContainText("media");

  // Remove unused: anonymous only, then every unused volume.
  const environment = JSON.parse((await request("/environments")).text)[0].id;
  assert.equal(
    (
      await request(`/environments/${environment}/volumes`, "POST", {
        name: "spare",
      })
    ).status,
    201,
  );
  await page.getByRole("button", { name: "Refresh volumes" }).click();
  await expect(table).toContainText("spare");
  await page.getByRole("button", { name: "Remove unused" }).click();
  await page.getByRole("button", { name: "Remove anonymous" }).click();
  await expect(page.getByRole("status")).toContainText(
    "Removed 1 volume(s), freeing 2.0 KiB.",
  );
  await expect(table).toContainText("spare");
  await page.getByRole("button", { name: "Remove unused" }).click();
  await page.getByRole("button", { name: "Remove all unused" }).click();
  await expect(table).not.toContainText("spare");
  await expect(table).toContainText("data");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "volumes.png"),
      fullPage: true,
    });

  // Viewers see volumes and nothing to change, and cannot browse host files.
  const viewerContext = await browser.newContext({
    viewport: { width: 390, height: 844 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer.getByLabel(fieldLabel("Username")).fill("volumes-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-volumes-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await viewer.getByRole("button", { name: "Open navigation" }).click();
  await openPage(viewer, "Volumes");
  const viewerTable = viewer.getByRole("table", { name: "Volumes" });
  await expect(viewerTable).toContainText("data");
  for (const name of ["Create volume", "Attach", "Remove", "Remove unused"])
    await expect(viewer.getByRole("button", { name })).toHaveCount(0);
  await viewerTable.getByRole("button", { name: "Details" }).first().click();
  await expect(viewer.locator("dialog[open]")).toContainText("/var/lib/data");
  await expect(
    viewer.getByRole("button", { name: "Browse files on the host" }),
  ).toHaveCount(0);
  assert.equal(
    (
      await request(
        `/environments/${environment}/volumes`,
        "POST",
        { name: "nope" },
        viewerContext,
      )
    ).status,
    403,
  );
  assert.ok(
    await viewer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  await viewerContext.close();
  assert.deepEqual(errors, []);
  console.log(
    "Volume browser checks passed: listing with users and sizes, creating with option validation, NFS options and labels, details, browsing files on the host within the mountpoint, attaching with a refused target then a queued replacement, a refused removal while in use, removal, pruning anonymous then all unused volumes, viewer limits and the mobile layout.",
  );
} finally {
  await browser.close();
  engine.close();
  server?.kill();
}
