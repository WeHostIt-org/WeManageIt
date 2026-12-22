import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import zlib from "node:zlib";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Plugin API 4 against the real server with Deno (set DENO_BIN for the
// server), using the example plugin in tests/fixtures/plugin-api4, which
// keeps its data in its own storage: chart sections and blocks, a row's
// detail with a file download and a reply that refreshes it, events from
// polling with their alerts, a webhook secret behind step-up, a signed
// webhook starting a Flow through a plugin trigger, the Flow's plugin
// steps, and the review of what the plugin may do.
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

// pack writes a .wmip bundle: a gzipped ustar archive.
function pack(dir) {
  const files = [];
  const walk = (d, prefix) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      if (e.isDirectory()) walk(path.join(d, e.name), prefix + e.name + "/");
      else files.push([prefix + e.name, fs.readFileSync(path.join(d, e.name))]);
    }
  };
  walk(dir, "");
  files.sort(([a], [b]) => (a < b ? -1 : 1));
  const blocks = [];
  for (const [name, body] of files) {
    const h = Buffer.alloc(512);
    h.write(name, 0, 100);
    h.write("0000644\0", 100);
    h.write("0000000\0", 108);
    h.write("0000000\0", 116);
    h.write(body.length.toString(8).padStart(11, "0") + "\0", 124);
    h.write("00000000000\0", 136);
    h.fill(" ", 148, 156);
    h.write("0", 156);
    h.write("ustar\0", 257);
    h.write("00", 263);
    let sum = 0;
    for (const b of h) sum += b;
    h.write(sum.toString(8).padStart(6, "0") + "\0 ", 148);
    blocks.push(h, body, Buffer.alloc((512 - (body.length % 512)) % 512));
  }
  blocks.push(Buffer.alloc(1024));
  return zlib.gzipSync(Buffer.concat(blocks));
}
const fixture = path.join(
  path.dirname(
    new URL(import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1"),
  ),
  "fixtures",
  "plugin-api4",
);
const plugin = "dev.wemanageit.fixture-desk";
const password = "browser-api4-password-2026";

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({
  viewport: { width: 1440, height: 1000 },
  acceptDownloads: true,
});
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/plugins-api4-${name}.png`,
      fullPage: true,
    });
}
async function call(urlPath, data, method = "POST") {
  const res = await page.request.fetch(base + urlPath, {
    method,
    headers,
    data,
  });
  assert.ok(res.ok(), urlPath + ": " + (await res.text()));
  return res.json();
}
const tab = (name) => page.getByRole("tab", { name, exact: true }).click();
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("desk-admin");
  await page.getByLabel(fieldLabel("Password")).fill(password);
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  // Install the example from an uploaded bundle, with two connections.
  const up = await page.request.fetch(base + "/api/plugins/uploads", {
    method: "POST",
    headers,
    data: pack(fixture),
  });
  assert.ok(up.ok(), await up.text());
  const upload = await up.json();
  const job = await call("/api/plugins/install", {
    source: upload.source,
    id: upload.manifest.id,
    version: upload.manifest.version,
    digest: upload.digest,
  });
  for (let i = 0; ; i++) {
    const j = await call("/api/jobs/" + job.id, undefined, "GET");
    if (j.state === "succeeded") break;
    assert.ok(i < 60 && j.state !== "failed", "install: " + j.state);
    await page.waitForTimeout(500);
  }
  const conns = {};
  for (const name of ["Main", "Spare"]) {
    const c = await call(`/api/plugins/${plugin}/connections`, {
      name,
      values: { instance: name.toLowerCase() },
    });
    await call(`/api/plugins/${plugin}/connections/${c.id}/test`);
    conns[name] = c.id;
  }
  await page.goto(`${base}/#plugin/${plugin}/clients`);
  await page.getByRole("combobox", { name: "Connection" }).selectOption({
    label: "Main",
  });
  // A toolbar action loads the demo data.
  await page.getByRole("button", { name: "Load demo data" }).click();
  await expect(page.getByText("Loaded demo data for main")).toBeVisible();

  // A row's detail: facts and a table bound to the client, and a PDF.
  await page.getByRole("button", { name: "Open Brook Studio" }).click();
  const client = page.locator("dialog", { hasText: "Client: Brook Studio" });
  await expect(client.getByText("ops@brook.example")).toBeVisible();
  await expect(client.getByText("inv-7")).toBeVisible();
  await expect(client.getByText("inv-1", { exact: true })).toHaveCount(0);
  await shot("client");
  await client.getByRole("button", { name: "Actions for inv-7" }).click();
  const [pdf] = await Promise.all([
    page.waitForEvent("download"),
    page.getByRole("menuitem", { name: "Download PDF", exact: true }).click(),
  ]);
  assert.equal(pdf.suggestedFilename(), "inv-7.pdf");
  const bytes = fs.readFileSync(await pdf.path());
  assert.ok(bytes.toString().startsWith("%PDF-1.4"), "the PDF's bytes");
  await client.getByRole("button", { name: "Close dialog" }).click();

  // A filter whose choices come from a handler (optionsFrom).
  await tab("Tickets");
  const byClient = page.getByRole("combobox", { name: "Client" });
  await expect(
    byClient.locator("option", { hasText: "Ada Hosting" }),
  ).toHaveCount(1);
  await byClient.selectOption({ label: "Ada Hosting" });
  await page.getByRole("button", { name: "Show", exact: true }).click();
  await expect(page.getByText("Invoice question")).toBeVisible();
  // Only shown rows count: the page may keep others in the DOM, hidden.
  await expect(
    page.getByText("Server unreachable").filter({ visible: true }),
  ).toHaveCount(0);
  await byClient.selectOption({ label: "—" });
  await page.getByRole("button", { name: "Show", exact: true }).click();

  // A ticket's thread with a reply form; replying refreshes the detail.
  await page.getByRole("button", { name: "Open Server unreachable" }).click();
  const ticket = page.locator("dialog", {
    hasText: "Ticket: Server unreachable",
  });
  await expect(ticket.getByText("Open", { exact: true })).toBeVisible();
  await ticket.getByLabel("Message").fill("We restarted the VPS.");
  await ticket.getByRole("button", { name: "Send reply" }).click();
  await expect(ticket.getByText("We restarted the VPS.")).toBeVisible();
  // The ticket's facts reload after the reply; the handler can be slow.
  await expect(ticket.getByText("Answered", { exact: true })).toBeVisible({
    timeout: 15000,
  });
  await ticket.getByRole("button", { name: "Close dialog" }).click();

  // Charts: a line chart of dates and a bar chart of counts, with their
  // data behind a disclosure, and a chart block in a view.
  await tab("Overview");
  // Each section calls the plugin's handler; the first calls can be slow.
  await expect(page.getByRole("img", { name: /^Income\. Paid: / })).toBeVisible(
    { timeout: 20000 },
  );
  await expect(
    page.getByRole("img", { name: /^Tickets by status\. Tickets: highest/ }),
  ).toBeVisible();
  await expect(
    page.getByRole("img", { name: /^Orders by product\./ }),
  ).toBeVisible();
  const axis = await page.locator(".bar-chart .chart-axis").allTextContents();
  assert.ok(!axis.some((t) => t.includes(".")), "counts get whole ticks");
  await shot("charts");

  // Events: polling raises alerts; the webhook needs a secret, made behind
  // a fresh sign-in and shown once.
  await tab("Events");
  await expect(page.getByText("Ticket and invoice check · Main")).toBeVisible();
  for (let i = 0; ; i++) {
    await page.getByRole("button", { name: "Refresh event sources" }).click();
    if (await page.getByText("warning alert raised").first().isVisible()) break;
    assert.ok(i < 40, "the poll raised no alerts");
    await page.waitForTimeout(2000);
  }
  await page
    .getByRole("row", { name: /Hook from the service · Main/ })
    .getByRole("button", { name: "Make secret" })
    .click();
  await page.getByRole("button", { name: "Make the secret" }).click();
  // A sign-in older than a few minutes is confirmed again first.
  const confirm = page.locator("dialog", { hasText: "Confirm it" });
  const made = page.locator("dialog", { hasText: "webhook secret" });
  const once = made.getByText("shows it only once");
  await expect(confirm.or(once).first()).toBeVisible();
  if (await confirm.isVisible()) {
    await confirm.getByLabel("Password").fill(password);
    await confirm.getByRole("button", { name: "Confirm" }).click();
  }
  await expect(once).toBeVisible();
  const [url, secret] = await made.locator("code").allTextContents();
  assert.equal(secret.length, 64);
  assert.ok(
    url.endsWith(`/hooks/plugin-events/${plugin}/service/${conns.Main}`),
  );
  await shot("secret");
  await made.getByRole("button", { name: "Done" }).click();

  // A Flow with the plugin's steps, started by a trigger on its event.
  const flow = await call("/api/flows", {
    name: "Provision accepted orders",
    definition: {
      summary: "",
      schema: { type: "object", properties: { event: { type: "object" } } },
      value: {
        modules: [
          {
            id: "create",
            value: {
              type: "plugin",
              path: `plugin:${plugin}:create-order`,
              "x-wmi-connection": "Main",
              input_transforms: {
                clientId: {
                  type: "javascript",
                  expr: "flow_input.event.data.clientId",
                },
                product: {
                  type: "javascript",
                  expr: "flow_input.event.data.product",
                },
              },
            },
          },
          {
            id: "accept",
            value: {
              type: "plugin",
              path: `plugin:${plugin}:accept-order`,
              "x-wmi-connection": "Main",
              input_transforms: {
                orderId: { type: "javascript", expr: "results.create.orderId" },
              },
            },
          },
        ],
      },
    },
  });
  await call("/api/triggers", {
    name: "Order accepted",
    kind: "plugin",
    config: { plugin, event: "orderAccepted" },
    flowId: flow.id,
    argument: "event",
    enabled: true,
  });
  const body = JSON.stringify({
    event: "OrderAccepted",
    orderId: "w1",
    product: "vps-large",
    clientId: "c1",
  });
  const sign = (s) =>
    "sha256=" + crypto.createHmac("sha256", s).update(body).digest("hex");
  const hook = (signature) =>
    page.request.fetch(url, {
      method: "POST",
      headers: { "X-Signature": signature },
      data: body,
    });
  assert.equal((await hook(sign("wrong"))).status(), 401);
  assert.equal((await (await hook(sign(secret))).json()).accepted, 1);
  assert.equal((await (await hook(sign(secret))).json()).accepted, 0);
  let run;
  for (let i = 0; ; i++) {
    const runs = await call(`/api/flows/${flow.id}/runs`, undefined, "GET");
    if (runs[0] && !["pending", "running"].includes(runs[0].state)) {
      run = await call(`/api/flow-runs/${runs[0].jobId}`, undefined, "GET");
      break;
    }
    assert.ok(i < 60, "the trigger started no run");
    await page.waitForTimeout(500);
  }
  assert.equal(run.state, "succeeded", JSON.stringify(run.steps));
  assert.deepEqual(
    run.steps.map((s) => [s.id, s.result?.orderId]),
    [
      ["create", "o1"],
      ["accept", "o1"],
    ],
  );

  // The Flow editor shows the plugin step, its connection and outputs.
  await page.goto(`${base}/#Flows`);
  await page.getByText("Provision accepted orders").first().click();
  await page.getByRole("button", { name: /^Step create: Plugin step/ }).click();
  const step = page.getByRole("complementary", { name: "Step create" });
  await expect(step.getByLabel("Plugin step")).toHaveValue(
    `plugin:${plugin}:create-order`,
  );
  await expect(step.getByLabel("Connection")).toHaveValue("Main");
  await expect(
    step.getByText("Returns orderId (string), total (number)."),
  ).toBeVisible();
  await shot("flow");

  // The review lists events, alerts, webhooks and Flow steps as wider
  // access.
  await page.goto(`${base}/#Marketplace`);
  await page
    .getByRole("navigation", { name: "Marketplace sections" })
    .getByRole("button", { name: /^Installed/ })
    .click();
  await page
    .locator("main article", { hasText: "Fixture Desk" })
    .getByRole("button")
    .first()
    .click();
  await tab("Permissions");
  await expect(page.getByText("Events and automation")).toBeVisible();
  await expect(
    page.getByText(
      /raises alerts: Ticket awaiting a reply for over 2 hours \(warning\)/,
    ),
  ).toBeVisible();
  await expect(page.getByText("Create an order")).toBeVisible();

  assert.deepEqual(errors, []);
  console.log("plugin API 4 browser checks passed");
} finally {
  await browser.close();
  server?.kill();
}
