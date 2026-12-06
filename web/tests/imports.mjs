import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import { createServer } from "node:http";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Importing from a fake Komodo Core through the Import page: read, map,
// select, apply and review results.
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

const exported = `
[[server]]
name = "edge-01"
tags = ["prod"]
[server.config]
address = "https://10.0.0.5:8120"

[[variable]]
name = "REGION"
value = "eu"

[[stack]]
name = "shop"
[stack.config]
server = "edge-01"
file_contents = "services:\\n  web:\\n    image: nginx:alpine\\n"

[[deployment]]
name = "api"
[deployment.config]
server = "edge-01"
image = { type = "Image", params = { image = "nginx:1" } }

[[alerter]]
name = "ops"
[alerter.config]
enabled = true
endpoint = { type = "Slack", params = { url = "https://hooks.slack.com/services/x" } }
`;
const komodo = createServer((req, res) => {
  let body = "";
  req.on("data", (c) => (body += c));
  req.on("end", () => {
    if (
      req.headers["x-api-key"] !== "key" ||
      req.headers["x-api-secret"] !== "secret"
    ) {
      res.writeHead(401).end(JSON.stringify({ error: "bad key" }));
      return;
    }
    const replies = {
      ExportAllResourcesToToml: { toml: exported },
      GetCoreInfo: { title: "Komodo Lab" },
      ListUsers: [{ username: "carol", enabled: true }],
    };
    res.setHeader("Content-Type", "application/json");
    res.end(JSON.stringify(replies[JSON.parse(body).type] ?? []));
  });
});
await new Promise((r) => komodo.listen(0, "127.0.0.1", r));
const komodoURL = `http://127.0.0.1:${komodo.address().port}`;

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
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), body: await r.json().catch(() => null) };
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("import-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-import-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const env = await request("/environments", "POST", {
    name: "edge-01",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  assert.equal(env.status, 200);
  await page.reload();
  await page
    .getByRole("navigation", { name: "Administration", exact: true })
    .getByRole("button", { name: "Import" })
    .click();

  // Portainer asks for a token; Komodo for a key and secret.
  await page.getByLabel("Portainer").check();
  await expect(page.getByLabel("Access token")).toBeVisible();
  await page.getByLabel("Komodo").check();
  await page.getByLabel("Komodo address").fill(komodoURL);
  await page.getByLabel("API key").fill("key");
  await page.getByLabel("API secret").fill("wrong");
  await page.getByRole("button", { name: "Read Komodo" }).click();
  await expect(page.getByRole("alert")).toContainText("bad key");
  await page.getByLabel("API secret").fill("secret");
  await page.getByRole("button", { name: "Read Komodo" }).click();

  const summary = page.getByRole("region", { name: "Import summary" });
  await expect(summary).toContainText("Komodo Lab");
  const servers = page.getByRole("table", { name: "Servers" });
  await expect(servers.getByLabel("Environment for edge-01")).toHaveValue(
    env.body.id,
  );
  const stacks = page.getByRole("table", { name: "Compose stacks" });
  await expect(stacks).toContainText("shop");
  await expect(stacks).toContainText("New");
  await expect(
    page.getByRole("table", { name: "Users" }).getByLabel("Import carol"),
  ).not.toBeChecked();
  await expect(page.getByRole("table", { name: "Settings" })).toContainText(
    "Komodo Lab",
  );

  // Unmapping a server holds its items back.
  await servers.getByLabel("Environment for edge-01").selectOption("");
  await expect(stacks).toContainText("Map its server");
  await expect(stacks.getByLabel("Import shop")).toBeDisabled();
  await servers.getByLabel("Environment for edge-01").selectOption(env.body.id);
  await expect(stacks.getByLabel("Import shop")).toBeChecked();

  // The local socket is not reachable here, so leave Docker objects out.
  await page.getByLabel("Select all Containers").uncheck();
  await page.getByLabel("Start containers and deploy stacks").uncheck();
  await page
    .getByRole("table", { name: "Users" })
    .getByLabel("Import carol")
    .check();
  await page
    .getByRole("table", { name: "Settings" })
    .getByLabel("Import Workspace name")
    .check();
  await page.getByRole("button", { name: /^Import \d+ item\(s\)$/ }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Import", exact: true })
    .click();
  const job = page.getByRole("dialog");
  await expect(job).toContainText("Imported 6 item(s), skipped 0, failed 0", {
    timeout: 20000,
  });
  await job.getByRole("button", { name: "Close dialog" }).click();
  await expect(stacks).toContainText("Imported");
  await expect(stacks).toContainText("Already here");
  await expect(page.getByRole("table", { name: "Alerters" })).toContainText(
    "Imported",
  );

  const created = await request("/alerters");
  assert.equal(created.body[0].name, "ops");
  assert.deepEqual(created.body[0].configured, ["url"]);
  assert.equal((await request("/settings")).body.instanceName, "Komodo Lab");

  await page.getByRole("button", { name: "All imports" }).click();
  const list = page.getByRole("table", { name: "Imports" });
  await expect(list).toContainText(komodoURL);
  await expect(list).toContainText("6 item(s)");

  await page.setViewportSize({ width: 390, height: 844 });
  await list.getByRole("button", { name: "Review" }).click();
  await expect(summary).toContainText("Komodo Lab");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Import overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Import browser checks passed: source choice, failed read, Komodo read, plan with mapping and statuses, unmapping, selection, apply, results, import list and mobile layout.",
  );
} finally {
  await browser.close();
  komodo.close();
  server?.kill();
}
