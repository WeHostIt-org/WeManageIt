import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";

// Pangolin connections and what they reach, against the real server and the
// Integration API stand-in (go build ./internal/modules/pangolin/pangolintest/standin),
// named by WMI_PANGOLIN_STANDIN.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
if (!process.env.WMI_PANGOLIN_STANDIN)
  throw new Error("Set WMI_PANGOLIN_STANDIN to the stand-in executable");
const standin = spawn(process.env.WMI_PANGOLIN_STANDIN, [], {
  windowsHide: true,
  stdio: ["pipe", "pipe", "inherit"],
});
const pangolin = await new Promise((resolve, reject) => {
  let output = "";
  standin.stdout.on("data", (data) => {
    output += data;
    if (output.includes("\n")) resolve(JSON.parse(output));
  });
  standin.on("exit", (code) => reject(new Error(`Stand-in exited ${code}`)));
});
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const checks = [];
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return r.json();
}
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("pangolin-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-pangolin-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page
    .getByRole("heading", { name: "Operations overview", exact: true })
    .waitFor();
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Integrations/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Pangolin", exact: true })
    .click();

  // A connection with an organization key and the stand-in's private CA,
  // tested without changing anything.
  await expect(page.getByText("No Pangolin connections yet")).toBeVisible();
  await page.getByRole("button", { name: "Add connection" }).click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Edge");
  await dialog.getByLabel("Integration API address").fill(pangolin.url);
  await dialog.getByLabel("Organization ID").fill(pangolin.org);
  await dialog
    .getByLabel("Dashboard address")
    .fill("https://pangolin.example.com");
  await dialog.getByLabel("API key").fill("wrong-key");
  await dialog.getByLabel("CA certificate").fill(pangolin.ca);
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toBeHidden();
  await page.getByRole("button", { name: "Test connection" }).click();
  const last = page.getByLabel("Last test");
  await expect(last).toContainText("Not working");
  await expect(last).toContainText("Pangolin refused the API key");
  await expect(last).not.toContainText("wrong-key");
  await page.getByRole("button", { name: "Edit Edge" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("API key")).toHaveAttribute(
    "placeholder",
    "Saved · leave empty to keep",
  );
  await dialog.getByLabel("API key").fill(pangolin.key);
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toBeHidden();
  await page.getByRole("button", { name: "Test connection" }).click();
  await expect(last).toContainText("Connected");
  await expect(last).toContainText("Organization Acme");
  await expect(page.getByRole("list", { name: "Checks" })).toContainText(
    "Sites: Readable",
  );
  const listed = await context.request.get(base + "/api/pangolin/connections");
  const raw = await listed.text();
  assert.ok(!raw.includes(pangolin.key), "the key came back from the API");
  checks.push(
    "connections with a private CA, read-only tests and write-only keys",
  );

  // What the key may do, learned by reads after the test.
  const caps = page.getByRole("region", { name: "Capabilities" });
  await expect(caps).toContainText("/public-resource routes");
  await expect(caps).toContainText("Enterprise edition");
  await expect(caps).toContainText("Create and update public resources");
  await expect(caps.getByText("unchecked").first()).toBeVisible();
  await page.getByRole("button", { name: "Check capabilities" }).click();
  await expect(caps).toContainText("Read the action audit log");
  checks.push("capabilities and edition");

  // The inventory: sites linked to servers, resources with their access and
  // each target's workload, settled by hand when it cannot be matched.
  await request("/environments", "POST", {
    name: "edge-01",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  await page.reload();
  const inventory = page.getByRole("region", { name: "Inventory" });
  await inventory.getByRole("button", { name: "Import now" }).click();
  const sites = page.getByRole("table", { name: "Pangolin sites" });
  await expect(sites).toContainText("Home lab");
  await expect(sites).toContainText("offline");
  const resources = page.getByRole("table", { name: "Pangolin resources" });
  await expect(resources.getByRole("row", { name: /Shop/ })).toContainText(
    "Pangolin sign-in",
  );
  await expect(resources.getByRole("row", { name: /Postgres/ })).toContainText(
    "No Pangolin authentication",
  );
  await expect(resources).toContainText("Its site is not linked to a server");
  await sites.getByLabel("Server for site Home lab").selectOption("edge-01");
  await expect(resources.getByRole("row", { name: /Shop/ })).toContainText(
    "Could not read the server's containers",
  );
  await resources
    .getByRole("row", { name: /Shop/ })
    .getByRole("button", { name: /Link target/ })
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Kind").selectOption("container");
  await dialog.getByLabel("Workload").fill("shop-web-1");
  await dialog.getByRole("button", { name: "Link", exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(resources.getByRole("row", { name: /Shop/ })).toContainText(
    "edge-01 / shop-web-1",
  );
  await expect(
    page.getByRole("table", { name: "Pangolin private resources" }),
  ).toContainText("10.20.0.0/24");
  await expect(page.getByLabel("Freshness")).toContainText("Imported");
  checks.push("inventory import, site links, access and target links");

  // Creating a site: the connector cannot be deployed to this server's
  // unreachable Docker, so the execution fails and its operation undoes
  // the site Pangolin created.
  await inventory.getByRole("button", { name: "Create site" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Site name").fill("Branch office");
  await dialog.getByLabel("Server").selectOption({ label: "edge-01" });
  await dialog.getByRole("button", { name: "Create site" }).click();
  await expect(inventory.getByRole("status")).toContainText(
    "Creating site Branch office as execution",
  );
  const operations = page.getByRole("region", { name: "Operations" });
  for (let i = 0; i < 40; i++) {
    await page.reload();
    if (
      (await operations.count()) &&
      (await operations.getByText("failed").count())
    )
      break;
    await page.waitForTimeout(500);
  }
  await expect(operations).toContainText("provision-site Branch office");
  await expect(operations).toContainText("create site");
  page.once("dialog", (d) => d.accept());
  await operations.getByRole("button", { name: "Undo" }).click();
  await expect(operations).toContainText("undone");
  await expect(operations).toContainText("(removed)");
  await page.getByRole("button", { name: "Import now" }).click();
  await expect(sites).not.toContainText("Branch office");
  // Adopting reads the server's containers, which this one cannot list.
  await sites
    .getByRole("button", { name: "Adopt connector for Home lab" })
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Container").fill("newt");
  await dialog.getByRole("button", { name: "Adopt" }).click();
  await expect(dialog.getByRole("alert")).toContainText(
    "Could not read the server's containers",
  );
  await dialog.getByRole("button", { name: "Cancel" }).click();
  checks.push("site creation undone after a failed deployment, adoption");

  // A change waits for another administrator's approval.
  const changes = page.getByRole("region", { name: "Changes" });
  await changes.getByRole("button", { name: "New change" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Open shop");
  await dialog.getByLabel("Resource").selectOption({ label: "Shop" });
  await dialog.getByLabel("Kind").selectOption("access");
  await dialog.getByLabel("Pangolin sign-in").selectOption("off");
  await dialog.getByRole("button", { name: "Save for approval" }).click();
  await expect(dialog).toBeHidden();
  await expect(changes).toContainText("Open shop");
  await expect(changes).toContainText("pending");
  await changes.getByRole("button", { name: "Approve" }).click();
  await expect(changes.getByRole("alert")).toContainText(
    "Another administrator must approve a change you wrote",
  );
  await expect(changes.getByRole("button", { name: "Run now" })).toHaveCount(0);
  checks.push("changes awaiting a second approver");

  // Health changes and events, and streaming them here.
  const events = page.getByRole("region", { name: "Pangolin events" });
  await expect(
    events.getByRole("table", { name: "Pangolin event list" }),
  ).toContainText("site:2 offline");
  // Pangolin streams over https, to the public origin.
  await events.getByRole("button", { name: "Stream events here" }).click();
  await expect(events.getByRole("alert")).toContainText(
    "set the public origin",
  );
  const settings = await request("/authentication/settings");
  await context.request.fetch(base + "/api/authentication/settings", {
    method: "PUT",
    data: { ...settings, publicUrl: "https://manage.example.com" },
    headers: { "X-WMI-Request": "1" },
  });
  await events.getByRole("button", { name: "Stream events here" }).click();
  await expect(events.getByRole("status")).toContainText(
    "Pangolin now streams events here.",
  );
  await expect(events.getByLabel("Event sources")).toContainText("Streamed");
  checks.push("health events and event streaming");

  // Protecting the self-hosted installation, and evidence that is not a
  // backup.
  const selfHosted = page.getByRole("region", { name: "Self-hosted Pangolin" });
  const evidenceHref = await selfHosted
    .getByRole("link", { name: "Export evidence" })
    .getAttribute("href");
  const evidence = await (
    await context.request.get(base + evidenceHref)
  ).json();
  assert.equal(evidence.kind, "configuration-evidence");
  assert.match(evidence.note, /It is not a backup/);
  await selfHosted
    .getByRole("button", { name: "Protect this Pangolin" })
    .click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Config directory")).toHaveValue(
    "/opt/pangolin/config",
  );
  await dialog.getByRole("button", { name: "Review recipe" }).click();
  await expect(dialog.getByRole("alert")).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  checks.push("protection recipe and evidence export");

  // The container's Networking & access, from its row on Containers. The
  // server's Docker socket is not reachable here, so the list is a fixture;
  // the access evidence is the real server's.
  await page.route("**/api/environments/*/containers/page?*", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            Id: "c".repeat(64),
            Names: ["/shop-web-1"],
            Image: "shop/web:2",
            State: "running",
            Status: "Up",
            Ports: [],
            Labels: {},
          },
        ],
        total: 1,
        offset: 0,
        limit: 50,
        states: { running: 1 },
      },
    }),
  );
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Infrastructure/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Containers", exact: true })
    .click();
  await page.getByLabel("Environment").selectOption({ label: "edge-01" });
  await page
    .getByRole("button", { name: /^More actions for shop-web-1/ })
    .first()
    .click();
  await page.getByRole("button", { name: "Networking & access" }).click();
  dialog = page.getByRole("dialog");
  const exposures = dialog.getByRole("list", { name: "Exposures" });
  await expect(exposures).toContainText("Shop");
  await expect(exposures).toContainText("shop.example.com");
  await expect(exposures).toContainText("Requires Pangolin sign-in");
  await expect(exposures).toContainText("via site Home lab (online)");
  await expect(
    dialog.getByRole("link", { name: "Open in Pangolin" }),
  ).toHaveAttribute(
    "href",
    "https://pangolin.example.com/acme/settings/resources/public/shop",
  );
  // Publishing starts from the same dialog: the linked site, verified
  // domains and roles are offered, and the plan is the server's (here it
  // cannot read the server's containers, so it says so).
  await dialog
    .getByRole("button", { name: "Publish through Pangolin" })
    .click();
  dialog = page.getByRole("dialog");
  const publish = dialog;
  await expect(publish.getByLabel("Site", { exact: true })).toHaveValue("1");
  await expect(publish.getByLabel("Domain", { exact: true })).toContainText(
    "example.com",
  );
  await expect(publish.getByLabel("Domain", { exact: true })).toContainText(
    "pending.example.net (unverified)",
  );
  await expect(publish.getByLabel("Operators")).toBeVisible();
  await expect(publish.getByLabel("Admin")).toHaveCount(0);
  await publish.getByLabel("Container port").fill("80");
  await publish.getByLabel("Subdomain").fill("web");
  await publish.getByLabel("Operators").check();
  await publish.getByRole("button", { name: "Review plan" }).click();
  await expect(dialog.getByRole("alert")).toContainText(
    "Could not read the server's containers",
  );
  await publish.getByLabel("Protocol").selectOption("tcp");
  await expect(publish.getByLabel("Proxy port")).toBeVisible();
  await expect(publish.getByLabel("Require Pangolin sign-in")).toHaveCount(0);
  // Closing it returns to Networking & access.
  await dialog.getByRole("button", { name: "Close dialog" }).click();
  await expect(page.getByRole("list", { name: "Exposures" })).toBeVisible();
  await page.getByRole("button", { name: "Close dialog" }).click();
  checks.push("a container's networking and access, and the publish dialog");

  // Findings filter by ingress (the scoring itself is covered in Go with
  // scanned images).
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Security & access/ })
    .click();
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Vulnerabilities", exact: true })
    .click();
  await page.getByRole("tab", { name: "Findings" }).click();
  const filtered = page.waitForResponse(
    (r) =>
      r.url().includes("/api/vulnerabilities/findings?") &&
      r.url().includes("ingress=unauthenticated") &&
      r.status() === 200,
  );
  await page
    .getByLabel("Ingress")
    .selectOption({ label: "Public without authentication" });
  await filtered;
  checks.push("findings filtered by ingress");

  // A restrict-network mitigation can contain a Pangolin resource.
  await page.getByRole("tab", { name: /^Exceptions/ }).click();
  await page.getByRole("button", { name: "Ask for an exception" }).click();
  const askForm = page
    .getByRole("dialog")
    .getByRole("form", { name: "Exception request" });
  await askForm.getByLabel("Exception").selectOption("mitigate");
  await askForm.getByLabel("Mitigation").selectOption("restrict-network");
  const contain = askForm.getByRole("group", { name: "Pangolin containment" });
  await contain
    .getByLabel("Restrict access in Pangolin while this lasts")
    .check();
  await contain
    .getByLabel("Resource")
    .selectOption({ label: "Shop (shop.example.com)" });
  await contain.getByLabel("Restriction").selectOption("sign-in");
  await expect(contain.getByLabel("Roles allowed")).toContainText("Operators");
  await contain.getByLabel("Restore access").selectOption("fixed");
  await askForm.getByLabel("Advisory").fill("CVE-2026-0001");
  await askForm.getByLabel("Scope").selectOption("environment");
  await askForm.getByLabel("Server").selectOption({ label: "edge-01" });
  await askForm
    .getByLabel("Justification")
    .fill("Only operators reach it until it is patched");
  await askForm.getByRole("button", { name: "Ask for approval" }).click();
  const exceptionsTable = page.getByRole("table", { name: "Exceptions" });
  await expect(exceptionsTable).toContainText(
    "Pangolin: sign-in required on resource",
  );
  await expect(exceptionsTable).toContainText("restored when fixed");
  checks.push("mitigations that contain a Pangolin resource");

  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Pangolin overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Pangolin browser checks passed: " + checks.join(", ") + ", mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
  standin.stdin.end();
  standin.kill();
}
