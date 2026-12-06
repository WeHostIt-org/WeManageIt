import { chromium, expect } from "@playwright/test";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Inventory ↔ Observe against the real server: the Observe tab of a
// Server, a Stack and a container opens Explore with that object's scoped
// metrics, logs and traces queries; a container's stored log line offers
// Related (its Server and container); a Stack deploy is listed under
// Recent Deploys. Run it against a fresh workspace:
//   WMI_BASE_URL=http://127.0.0.1:8080 WMI_SETUP_TOKEN=... npm run test:inventory-observe
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a fresh test workspace",
  );

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1440, height: 1100 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/inventory-observe-${name}.png`,
      fullPage: true,
    });
}
async function api(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  return r.json();
}
// open loads a page address afresh (a hash change alone keeps the app's
// Server list from before the fixtures existed).
async function open(path) {
  await page.goto(base + path);
  await page.reload();
}
// exploreQuery reads the first query of the Explore address.
function exploreQuery() {
  const hash = new URL(page.url()).hash;
  assert.match(hash, /^#observe\/explore\?/);
  const p = new URLSearchParams(hash.slice(hash.indexOf("?") + 1));
  const q = JSON.parse(p.get("queries"));
  return { ds: p.get("ds"), text: String(q[0].expr ?? q[0].query) };
}
// entryPoints opens a detail page's Observe tab and follows each Open in
// Explore, checking the scoped query.
async function entryPoints(hash, name, want) {
  for (const [signal, ds, re] of [
    ["metrics", "wmi-metrics", want.metrics],
    ["logs", "wmi-logs", want.logs],
    ["traces", "wmi-traces", want.traces],
  ]) {
    await open("/" + hash);
    await expect(page.getByRole("tab", { name: "Observe" })).toHaveAttribute(
      "aria-selected",
      "true",
    );
    await expect(
      page.getByRole("heading", { name: "Recent Deploys" }),
    ).toBeVisible();
    await page
      .getByRole("link", { name: `Open ${name} ${signal} in Explore` })
      .click();
    await page.waitForURL(/#observe\/explore\?/);
    await expect(
      page.getByRole("heading", { name: "Explore", level: 1 }),
    ).toBeVisible();
    const q = exploreQuery();
    assert.equal(q.ds, ds, `${name} ${signal} data source`);
    assert.match(q.text, re, `${name} ${signal} query`);
    // Explore runs the query it was opened with.
    await expect(page.getByText(/^Ran /)).toBeVisible({ timeout: 15000 });
  }
}

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("observe-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-observe-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page.getByRole("heading", { name: "Operations overview" }).waitFor();
  await api("/jobs/settings", "PUT", {
    concurrency: 2,
    timeoutMinutes: 5,
    paused: true,
  });
  const env = await api("/environments", "POST", {
    name: "Edge One",
    endpoint: "unix:///var/run/docker.sock",
    tags: [],
  });
  const stack = await api("/stacks", "POST", {
    name: "shop",
    environmentId: env.id,
    definition: "services:\n  web:\n    image: nginx:1.27\n",
  });
  // A deploy execution; the queue is paused, so it waits, but it counts.
  await api(`/stacks/${stack.id}/deploy`, "POST", { version: stack.version });
  // A log line from the Stack's container, sent over OTLP with a token
  // bound to the Server (so Core labels it wmi_environment).
  const ingest = await api("/observe/ingest-tokens", "POST", {
    name: "inventory-observe",
    signals: ["logs", "metrics"],
    environmentId: env.id,
  });
  // cAdvisor-style samples of the Stack's container, as the agent sends.
  const ms = Date.now();
  const series = `name="shop-web-1",container_label_com_docker_compose_project="shop"`;
  const metrics = await context.request.post(
    base + "/ingest/v1/import/prometheus",
    {
      headers: {
        Authorization: "Bearer " + ingest.token,
        "Content-Type": "text/plain",
      },
      data:
        [0, 1, 2, 3]
          .map((i) => {
            const t = ms - (3 - i) * 60000;
            return `container_cpu_usage_seconds_total{${series}} ${10 + i * 6} ${t}\ncontainer_memory_working_set_bytes{${series}} ${50e6 + i * 1e6} ${t}`;
          })
          .join("\n") + "\n",
    },
  );
  assert.ok(
    metrics.ok(),
    "metrics import: " + metrics.status() + " " + (await metrics.text()),
  );
  const now = BigInt(Date.now()) * 1000000n;
  const sent = await context.request.post(base + "/otlp/v1/logs", {
    headers: {
      Authorization: "Bearer " + ingest.token,
      "Content-Type": "application/json",
    },
    data: {
      resourceLogs: [
        {
          resource: {
            attributes: [
              { key: "service.name", value: { stringValue: "web" } },
              { key: "container.name", value: { stringValue: "shop-web-1" } },
            ],
          },
          scopeLogs: [
            {
              logRecords: [
                {
                  timeUnixNano: String(now),
                  severityText: "INFO",
                  body: { stringValue: "GET /checkout 200" },
                },
              ],
            },
          ],
        },
      ],
    },
  });
  assert.ok(
    sent.ok(),
    "OTLP logs: " + sent.status() + " " + (await sent.text()),
  );

  const id = env.id.replace(/[-]/g, "\\-");
  await entryPoints(`#server/${env.id}/observe`, "Edge One", {
    metrics: new RegExp(
      `node_cpu_seconds_total\\{mode="idle", wmi_environment="${id}"\\}`,
    ),
    logs: new RegExp(`^\\{wmi_environment="${id}"\\}$`),
    traces: new RegExp(`^\\{ resource\\.wmi_environment = "${id}" \\}$`),
  });
  await entryPoints(`#stack/${stack.id}/observe`, "shop", {
    metrics: /container_label_com_docker_compose_project="shop"/,
    logs: new RegExp(`^\\{wmi_environment="${id}", compose_project="shop"\\}$`),
    traces: /resource\.service\.namespace = "shop"/,
  });
  await entryPoints(`#container/${env.id}/shop-web-1/observe`, "shop-web-1", {
    metrics: /name="shop-web-1"/,
    logs: new RegExp(`^\\{wmi_environment="${id}", container="shop-web-1"\\}$`),
    traces: /resource\.container\.name = "shop-web-1"/,
  });

  // The Stack's deploy is listed for the Stack and marked on its charts,
  // which draw its container's samples.
  await open(`/#stack/${stack.id}/observe`);
  await expect(
    page.locator(".ox-deploys").getByText("shop · Edge One"),
  ).toBeVisible({ timeout: 40000 });
  await expect(page.getByText(/No container metrics/)).toHaveCount(0);
  await expect(
    page
      .getByRole("button", { name: /^Annotation at .*shop · Edge One/ })
      .first(),
  ).toBeVisible({ timeout: 40000 });
  await shot("stack");
  // A Server without an agent has no host metrics, and says so.
  await open(`/#server/${env.id}/observe`);
  await expect(
    page.getByText(/No host metrics in this time range/),
  ).toBeVisible({
    timeout: 15000,
  });

  // The container's stored line offers Related: its Server and container.
  await open(`/#container/${env.id}/shop-web-1/observe`);
  await page
    .locator(".obs-log-row", { hasText: "GET /checkout 200" })
    .getByRole("button", { name: "Show details" })
    .click();
  await page.getByRole("button", { name: "Related", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "Related" });
  await expect(dialog.getByText("Edge One")).toBeVisible();
  await expect(
    dialog.getByRole("link", { name: "Open Server" }),
  ).toHaveAttribute("href", `#server/${env.id}/observe`);
  await expect(
    dialog.getByRole("link", { name: "Open Container" }),
  ).toBeVisible();
  await shot("related");
  // Logs of the container from Related open Explore scoped to it.
  await dialog.getByRole("link", { name: "Logs" }).last().click();
  await page.waitForURL(/#observe\/explore\?/);
  assert.match(exploreQuery().text, /container="shop-web-1"/);
  // Explore offers Related for the objects its results name.
  await expect(
    page.getByRole("group", { name: "Related objects" }).getByRole("button", {
      name: "Edge One · shop-web-1",
    }),
  ).toBeVisible({ timeout: 15000 });
  await shot("explore");

  assert.deepEqual(errors, [], "page errors");
  console.log("Inventory ↔ Observe checks passed");
} finally {
  await browser.close();
}
