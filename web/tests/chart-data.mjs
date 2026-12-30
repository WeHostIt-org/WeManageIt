import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// Show Data under a chart, against the real server with one monitor's
// history made up here: search, sorting, the date range, CSV of what shows,
// and a height set by keyboard or pointer that is kept. WMI_SCREENSHOTS
// saves screenshots there.
const base = process.env.WMI_BASE_URL,
  token = process.env.WMI_SETUP_TOKEN,
  shots = process.env.WMI_SCREENSHOTS;
if (!base || !token)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN of a disposable Core");
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
// A zone of its own shows that From and To follow the clocks on the page.
const page = await browser.newPage({
  viewport: { width: 1440, height: 1000 },
  timezoneId: "America/Toronto",
});
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const shot = (name) =>
  shots && page.screenshot({ path: `${shots}/chart-data-${name}.png` });

// 700 checks, five minutes apart; the 100th is the slowest and the 50th
// has no sample.
const step = 5 * 60_000,
  count = 700,
  last = Math.floor(Date.now() / step) * step,
  at = (i) => last - (count - 1 - i) * step;
const latency = (i) => (i === 50 ? null : i === 100 ? 4321 : 100 + (i % 90));
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("chart-admin");
  await page.getByLabel(fieldLabel("Password")).fill("browser-chart-data-2026");
  await createWorkspace(page);
  const made = await page.request.post(base + "/api/uptime/monitors", {
    headers: { "X-WMI-Request": "1" },
    data: { name: "Checkout API", type: "push", intervalSeconds: 3600 },
  });
  assert.ok(made.ok(), await made.text());
  const { id } = await made.json();
  await page.route(`**/api/uptime/monitors/${id}/stats**`, (route) =>
    route.fulfill({
      json: {
        range: "24h",
        bucketSeconds: 300,
        uptime: 1,
        avgLatency: 150,
        buckets: Array.from({ length: count }, (_, i) => ({
          at: new Date(at(i)).toISOString(),
          up: 1,
          down: 0,
          maintenance: 0,
          avgLatency: latency(i),
          minLatency: latency(i),
          maxLatency: latency(i),
        })),
      },
    }),
  );
  await page.goto(`${base}/#monitor/${id}`);
  const data = page.locator("details.chart-data");
  await expect(data).toBeVisible();
  await expect(page.locator(".data-table")).toHaveCount(0);
  await data.getByText("Show Data").click();
  const box = data.getByRole("region", { name: /: data$/ }),
    rows = data.locator("tbody tr"),
    status = data.getByRole("status"),
    first = rows.first().locator("td").first();
  await expect(status).toHaveText("700 samples");
  await expect(rows).toHaveCount(500);
  await data.getByRole("button", { name: "Show 200 More" }).click();
  await expect(rows).toHaveCount(700);
  await shot("open");

  // The box scrolls by itself, so the page does not grow with the rows.
  const size = await box.evaluate((e) => [e.clientHeight, e.scrollHeight]);
  assert.ok(size[0] < 400 && size[1] > 5000, `box is ${size}`);

  // Sorting looks at every row; a missing sample stays last both ways.
  const sorter = data.getByRole("button", { name: /\(ms\)/ }).first();
  await sorter.click();
  await expect(first).toHaveText("100.0");
  await expect(rows.last().locator("td").first()).toHaveText("No sample");
  await sorter.click();
  await expect(first).toHaveText("4321.0");
  await expect(rows.last().locator("td").first()).toHaveText("No sample");
  await expect(
    data.getByRole("columnheader", { name: /\(ms\)/ }).first(),
  ).toHaveAttribute("aria-sort", "descending");

  const search = data.getByLabel("Search");
  await search.fill("no sample");
  await expect(status).toHaveText("1 of 700 samples");
  await search.fill("nothing like this");
  await expect(data.getByText(/No samples match/)).toBeVisible();
  await expect(data.getByRole("button", { name: "Export CSV" })).toBeDisabled();
  await data.getByRole("button", { name: "Clear Filters" }).click();

  // The range holds both of its minutes, on the page's own clocks.
  const local = (ms) =>
    new Date(ms)
      .toLocaleString("sv-SE", { timeZone: "America/Toronto" })
      .slice(0, 16)
      .replace(" ", "T");
  await data.getByLabel("From").fill(local(at(99)));
  await data.getByLabel("To", { exact: true }).fill(local(at(103)));
  await expect(status).toHaveText("5 of 700 samples");
  await shot("filtered");

  // CSV holds what shows, in the order it shows.
  const [file] = await Promise.all([
    page.waitForEvent("download"),
    data.getByRole("button", { name: "Export CSV" }).click(),
  ]);
  assert.match(file.suggestedFilename(), /^response-time-over-.*\.csv$/);
  const lines = readFileSync(await file.path(), "utf8").split("\r\n");
  assert.equal(lines.length, 6);
  assert.match(lines[0], /^Time,/);
  assert.ok(
    lines[1].startsWith(`${new Date(at(100)).toISOString()},4321`),
    lines[1],
  );

  // The height follows the keys and the pointer, and stays for next time.
  const grip = data.getByRole("separator", { name: "Table height" });
  await grip.focus();
  await page.keyboard.press("ArrowDown");
  await expect(grip).toHaveAttribute("aria-valuenow", "360");
  await grip.scrollIntoViewIfNeeded();
  const g = await grip.boundingBox();
  await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2);
  await page.mouse.down();
  await page.mouse.move(g.x + g.width / 2, g.y + g.height / 2 - 100, {
    steps: 4,
  });
  await page.mouse.up();
  await expect(grip).toHaveAttribute("aria-valuenow", "260");
  await page.reload();
  await data.getByText("Show Data").click();
  await expect(grip).toHaveAttribute("aria-valuenow", "260");

  // On a phone the filters stack and only the box scrolls sideways.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.waitForTimeout(600);
  await search.scrollIntoViewIfNeeded();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
    "the page scrolls sideways on a phone",
  );
  assert.deepEqual(errors, []);
  console.log("ok  a chart's data can be searched, sorted, narrowed and saved");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  await browser.close();
}
