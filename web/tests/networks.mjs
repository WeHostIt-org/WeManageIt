import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { fieldLabel, openPage } from "./support.mjs";

// Use a fresh dedicated database/workspace. WMI_FIXTURE_CERT/KEY serve a fake
// Docker engine over TLS that keeps networks in memory.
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

const networks = {
  b: {
    Id: "b".repeat(64),
    Name: "bridge",
    Driver: "bridge",
    Scope: "local",
    IPAM: { Config: [{ Subnet: "172.17.0.0/16", Gateway: "172.17.0.1" }] },
    Containers: {},
  },
  h: {
    Id: "h".repeat(64),
    Name: "host",
    Driver: "host",
    Scope: "local",
    IPAM: { Config: [] },
    Containers: {},
  },
};
const requests = [];
const find = (ref) =>
  Object.values(networks).find((n) => n.Id === ref || n.Name === ref);
const engine = https.createServer({ key, cert: certificate }, (req, res) => {
  let body = "";
  req.on("data", (d) => (body += d));
  req.on("end", () => {
    res.setHeader("Content-Type", "application/json");
    const route = new URL(req.url, "https://e").pathname.replace(
      /^\/v1\.\d+/,
      "",
    );
    const send = (status, value) => {
      res.writeHead(status);
      res.end(value === undefined ? "" : JSON.stringify(value));
    };
    requests.push(`${req.method} ${route} ${body}`);
    const parts = route.split("/").filter(Boolean);
    if (route === "/version") return send(200, { ApiVersion: "1.47" });
    if (route === "/info")
      return send(200, {
        Name: "fixture",
        ServerVersion: "27",
        OperatingSystem: "Linux",
        NCPU: 1,
        MemTotal: 1,
        Containers: 1,
        ContainersRunning: 1,
      });
    if (route === "/containers/json")
      return send(200, [
        {
          Id: "c".repeat(64),
          Names: ["/web"],
          Image: "nginx",
          State: "running",
          Status: "Up",
          Ports: [],
          Labels: {},
        },
      ]);
    if (route === "/networks" && req.method === "GET")
      return send(
        200,
        Object.values(networks).map(({ Id, Name, Driver }) => ({
          Id,
          Name,
          Driver,
        })),
      );
    if (route === "/networks/create") {
      const input = JSON.parse(body);
      if (find(input.Name))
        return send(409, {
          message: `network with name ${input.Name} already exists`,
        });
      const id = String(Object.keys(networks).length).padStart(64, "9");
      networks[id] = {
        Id: id,
        Name: input.Name,
        Driver: input.Driver,
        Scope: "local",
        Internal: input.Internal,
        Attachable: input.Attachable,
        EnableIPv6: input.EnableIPv6,
        Options: input.Options,
        Labels: input.Labels,
        IPAM: { Config: input.IPAM.Config },
        Containers: {},
      };
      return send(201, { Id: id, Warning: "" });
    }
    if (route === "/networks/prune") {
      const removed = [];
      for (const [id, n] of Object.entries(networks))
        if (
          !["bridge", "host", "none"].includes(n.Name) &&
          !Object.keys(n.Containers).length
        ) {
          removed.push(n.Name);
          delete networks[id];
        }
      return send(200, { NetworksDeleted: removed });
    }
    const n = parts[0] === "networks" ? find(parts[1]) : undefined;
    if (parts[0] === "networks" && !n)
      return send(404, { message: "network not found" });
    if (parts.length === 2 && req.method === "DELETE") {
      if (Object.keys(n.Containers).length)
        return send(403, { message: `network ${n.Name} has active endpoints` });
      delete networks[Object.keys(networks).find((k) => networks[k] === n)];
      return send(204);
    }
    if (parts.length === 2) return send(200, n);
    if (parts[2] === "connect") {
      const input = JSON.parse(body);
      n.Containers["c".repeat(64)] = {
        Name: input.Container,
        IPv4Address:
          (input.EndpointConfig.IPAMConfig?.IPv4Address || "10.50.0.2") + "/24",
      };
      return send(200);
    }
    if (parts[2] === "disconnect") {
      n.Containers = {};
      return send(200);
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
  await page.getByLabel(fieldLabel("Username")).fill("networks-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-networks-password-2026");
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
        username: "networks-viewer",
        password: "browser-networks-viewer-2026",
        role: "viewer",
      },
    ],
  ])
    assert.ok([200, 201].includes((await request(route, "POST", body)).status));
  await page.reload();

  await openPage(page, "Networks");
  const table = page.getByRole("table", { name: "Networks" });
  const bridge = table.getByRole("row", { name: /bridge/ });
  await expect(bridge).toContainText("predefined");
  await expect(bridge).toContainText("172.17.0.0/16");
  await expect(
    bridge.getByRole("button", { name: /^More actions for / }),
  ).toHaveCount(0);

  // Create, with validation of the gateway.
  await page.getByRole("button", { name: "Create network" }).first().click();
  const form = page.locator("dialog", { hasText: "Create network" });
  await form.getByLabel("Network name").fill("backend");
  await form.getByLabel("Subnet").fill("10.50.0.0/24");
  await form.getByLabel("Gateway").fill("10.60.0.1");
  await form.getByLabel("Internal (no outside access)").check();
  await form
    .getByLabel("Driver options")
    .fill("com.docker.network.bridge.name=br-backend");
  await form.getByLabel("Labels").fill("team=web");
  await form.getByRole("button", { name: "Create network" }).first().click();
  await expect(form).toContainText("must be an address inside 10.50.0.0/24");
  await form.getByLabel("Gateway").fill("10.50.0.1");
  await form.getByRole("button", { name: "Create network" }).first().click();
  await expect(form).toHaveCount(0);
  const backend = table.getByRole("row", { name: /backend/ });
  await expect(backend).toContainText("internal");
  await expect(backend).toContainText("Unused");
  assert.ok(
    requests.some(
      (r) =>
        r.includes("/networks/create") &&
        r.includes('"Gateway":"10.50.0.1"') &&
        r.includes("br-backend"),
    ),
  );

  // Connect a container with an alias and address.
  await backend.getByRole("button", { name: "Connect" }).click();
  const connect = page.locator("dialog", { hasText: "Connect to backend" });
  await expect(connect.getByLabel("Container")).toHaveValue("web");
  await connect.getByLabel("Aliases").fill("api");
  await connect.getByLabel("IPv4 address").fill("10.50.0.20");
  await connect.getByRole("button", { name: "Connect" }).click();
  await expect(connect).toHaveCount(0);
  await expect(backend).toContainText("1 attached");
  assert.ok(
    requests.some(
      (r) =>
        r.includes("/connect") &&
        r.includes('"Aliases":["api"]') &&
        r.includes("10.50.0.20"),
    ),
  );

  // Removing an attached network explains why it cannot be removed.
  await backend.getByRole("button", { name: /^More actions for / }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .locator("dialog", { hasText: "Remove Network “backend”?" })
    .getByRole("button", { name: "Remove network" })
    .click();
  await expect(page.getByRole("alert")).toContainText(
    "Disconnect the containers",
  );

  // Details, then disconnect and remove.
  await backend.getByRole("button", { name: "Details" }).click();
  const details = page.locator("dialog", { hasText: "Network backend" });
  await expect(details).toContainText("10.50.0.0/24 via 10.50.0.1");
  await expect(details).toContainText("team=web");
  const attached = details.getByRole("table", { name: "Attached containers" });
  await expect(attached).toContainText("10.50.0.20/24");
  await attached.getByRole("button", { name: "Disconnect" }).click();
  await expect(details).toContainText("No containers are attached.");
  await details.getByRole("button", { name: "Close dialog" }).click();
  await backend.getByRole("button", { name: /^More actions for / }).click();
  await page.getByRole("menuitem", { name: "Remove" }).click();
  await page
    .locator("dialog", { hasText: "Remove Network “backend”?" })
    .getByRole("button", { name: "Remove network" })
    .click();
  await expect(page.getByRole("status")).toContainText("Removed backend.");
  await expect(table).not.toContainText("backend");

  // Remove unused networks.
  assert.equal(
    (
      await request(
        `/environments/${JSON.parse((await request("/environments")).text)[0].id}/networks`,
        "POST",
        { name: "leftover" },
      )
    ).status,
    201,
  );
  await page.getByRole("button", { name: "Refresh networks" }).click();
  await expect(table).toContainText("leftover");
  await page.getByRole("button", { name: "Remove unused" }).click();
  await page.getByRole("button", { name: "Remove unused networks" }).click();
  await expect(page.getByRole("status")).toContainText("Removed leftover.");
  if (process.env.WMI_SCREENSHOT_DIR)
    await page.screenshot({
      path: path.join(process.env.WMI_SCREENSHOT_DIR, "networks.png"),
      fullPage: true,
    });

  // Viewers see networks and nothing to change.
  const viewerContext = await browser.newContext({
    viewport: { width: 390, height: 844 },
  });
  const viewer = await viewerContext.newPage();
  viewer.on("pageerror", (e) => errors.push(e.message));
  await viewer.goto(base);
  await viewer.getByLabel(fieldLabel("Username")).fill("networks-viewer");
  await viewer
    .getByLabel(fieldLabel("Password"))
    .fill("browser-networks-viewer-2026");
  await viewer.getByRole("button", { name: "Sign In", exact: true }).click();
  await viewer.getByRole("button", { name: "Open navigation" }).click();
  await openPage(viewer, "Networks");
  await expect(viewer.getByRole("table", { name: "Networks" })).toContainText(
    "bridge",
  );
  await expect(
    viewer.getByRole("button", { name: "Create network" }),
  ).toHaveCount(0);
  await expect(viewer.getByRole("button", { name: "Connect" })).toHaveCount(0);
  assert.ok(
    await viewer.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  );
  await viewerContext.close();
  assert.deepEqual(errors, []);
  console.log(
    "Network browser checks passed: predefined networks, creating with subnet validation, driver options and labels, connecting with an alias and address, a refused removal while attached, details, disconnecting, removal, pruning, viewer limits and the mobile layout.",
  );
} finally {
  await browser.close();
  engine.close();
  server?.kill();
}
