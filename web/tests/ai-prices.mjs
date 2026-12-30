// AI model prices from a price list, on a real server: an administrator
// turns updates on, the list's prices show with where they came from, an
// own price wins, and a list that breaks keeps the earlier prices.
//
// Core must trust the fixture's certificate: start it with SSL_CERT_FILE
// set to WMI_FIXTURE_CERT (for 127.0.0.1), and give its key.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createServer } from "node:https";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN,
  { WMI_FIXTURE_CERT: cert, WMI_FIXTURE_KEY: key } = process.env;
if (!base || !token || !cert || !key)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a new server, and WMI_FIXTURE_CERT and WMI_FIXTURE_KEY",
  );

const entry = (provider, input, output, more = {}) => ({
  litellm_provider: provider,
  mode: "chat",
  input_cost_per_token: input / 1e6,
  output_cost_per_token: output / 1e6,
  ...more,
});
let list = {
  "test-model-a": entry("openai", 1.25, 10),
  "gemini/test-model-b": entry("gemini", 0.075, 0.3),
};
for (let i = 0; i < 40; i++)
  list[`xai/bulk-${String(i).padStart(2, "0")}`] = entry("xai", 1, 2);
let asked = 0;
const source = createServer(
  { cert: readFileSync(cert), key: readFileSync(key) },
  (_, res) => {
    asked++;
    if (!list) return res.writeHead(503).end("down");
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify(list));
  },
);
await new Promise((ok) => source.listen(0, "127.0.0.1", ok));
const listURL = `https://127.0.0.1:${source.address().port}/prices.json`;

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const call = async (path, method, data) => {
  const res = await page.request.fetch(base + path, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(res.ok(), `${method} ${path}: ${await res.text()}`);
  return res.json();
};
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("price-admin");
  await page.getByLabel(fieldLabel("Password")).fill("browser-ai-prices-2026");
  await createWorkspace(page);
  const settings = await call("/api/flows/settings", "GET");
  await call("/api/flows/settings", "PUT", {
    ...settings,
    privateHosts: ["127.0.0.1"],
  });
  await call("/api/flows/ai/prices/source", "PUT", {
    enabled: false,
    url: listURL,
  });
  await page.goto(base + "/#AI%20usage");
  const table = page.getByRole("table", { name: "Model prices" });
  const row = (model) => table.getByRole("row").filter({ hasText: model });
  await expect(row("claude-opus-5-5")).toContainText("Built in");
  await expect(row("test-model-a")).toHaveCount(0);
  assert.equal(asked, 0, "Core asked for the list before it was turned on");

  await page
    .getByRole("checkbox", { name: /Update Prices Automatically/ })
    .check();
  await expect(page.getByText(/42 prices, 42 new or changed/)).toBeVisible();
  const search = page.getByLabel("Search prices");
  await search.fill("test-model");
  await expect(row("test-model-a")).toContainText("$1.25");
  await expect(row("test-model-a")).toContainText("OpenAI");
  await expect(row("test-model-a")).toContainText("127.0.0.1");
  await expect(row("test-model-b")).toContainText("$0.075");
  await expect(row("claude-opus-5-5")).toHaveCount(0);
  await search.fill("");
  await expect(table.locator("tbody tr")).toHaveCount(25);
  await page.getByRole("button", { name: /^Show All \d+ Prices$/ }).click();
  await expect(row("bulk-39")).toBeVisible();
  await page.getByRole("button", { name: "Show Fewer" }).click();
  console.log("ok  the list's prices show with where they came from");

  await search.fill("test-model-a");
  await page
    .getByRole("button", { name: "Edit the price of test-model-a" })
    .click();
  await page.getByLabel("Input, per million tokens").fill("3");
  await page.getByRole("button", { name: "Save Price", exact: true }).click();
  await expect(row("test-model-a")).toContainText("Custom, by price-admin");
  list["test-model-a"] = entry("openai", 2, 10);
  await page.getByRole("button", { name: "Update Now" }).click();
  await expect(page.getByText(/42 prices, 1 new or changed/)).toBeVisible();
  await expect(row("test-model-a")).toContainText("$3.00");
  await page
    .getByRole("button", { name: "Edit the price of test-model-a" })
    .click();
  await page.getByRole("button", { name: "Remove Price" }).click();
  await expect(row("test-model-a")).toContainText("$2.00");
  console.log("ok  an own price wins until it is removed");

  list = null;
  await search.fill("");
  await page.getByRole("button", { name: "Update Now" }).click();
  await expect(page.getByText(/answered 503/).first()).toBeVisible();
  await search.fill("test-model-a");
  await expect(row("test-model-a")).toContainText("$2.00");
  await search.fill("");
  await page
    .getByRole("checkbox", { name: /Update Prices Automatically/ })
    .scrollIntoViewIfNeeded();
  if (process.env.WMI_SCREENSHOTS)
    await page.screenshot({
      path: `${process.env.WMI_SCREENSHOTS}/ai-prices.png`,
    });
  await page.setViewportSize({ width: 390, height: 844 });
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "the prices overflow on a phone",
  );
  console.log("ok  a list that breaks keeps the earlier prices");
  assert.deepEqual(errors, []);
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
  source.close();
}
