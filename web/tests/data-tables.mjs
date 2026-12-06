import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Database Studio against the real server and a real PostgreSQL database
// (TEST_DATABASE_URL): choosing the database, creating a table from the
// form with its SQL previewed, adding and editing rows, the SQL console,
// table history, and the phone layout.
const base = process.env.WMI_BASE_URL;
const database = process.env.TEST_DATABASE_URL;
if (!base || !database)
  throw new Error("Set WMI_BASE_URL and TEST_DATABASE_URL");
const shots = process.env.WMI_SCREENSHOT_DIR;
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    windowsHide: true,
    stdio: ["ignore", "pipe", "pipe"],
  });
  token = await new Promise((resolve, reject) => {
    let output = "";
    const timeout = setTimeout(
      () => reject(new Error("Server startup timed out")),
      60000,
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
const errors = [];
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
const shot = (p, name) =>
  shots ? p.screenshot({ path: path.join(shots, name + ".png") }) : null;
const schema = "studio_" + Date.now().toString(36);
const workspace = "00000000-0000-4000-8000-000000000001";
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("dt-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-dt-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const pg = new URL(database);
  const created = await page.request.post(base + "/api/connection-resources", {
    headers,
    data: {
      workspaceId: workspace,
      name: "warehouse",
      type: "postgresql",
      value: {
        host: pg.hostname,
        port: Number(pg.port || 5432),
        user: decodeURIComponent(pg.username),
        password: "unused",
        dbname: pg.pathname.slice(1),
        sslmode: "disable",
      },
    },
  });
  assert.equal(created.status(), 200, await created.text());

  // Choosing the database, then a schema of its own for this test.
  await page.goto(base + "/#Data%20tables");
  await page.getByRole("button", { name: "Choose a database" }).click();
  let dialog = page.getByRole("dialog");
  await dialog
    .getByLabel("PostgreSQL resource")
    .selectOption({ label: "warehouse" });
  await dialog.getByLabel("Schemas").fill("public");
  await dialog.getByRole("button", { name: "Use this database" }).click();
  await expect(page.getByRole("region", { name: "Database" })).toContainText(
    "warehouse",
  );
  const made = await page.request.post(
    base + `/api/workspaces/${workspace}/datatables/change`,
    {
      headers,
      data: { action: "create_schema", schema },
    },
  );
  assert.equal(made.status(), 200, await made.text());
  const configured = await page.request.put(
    base + `/api/workspaces/${workspace}/datatables`,
    {
      headers,
      data: {
        resourceId: JSON.parse(await created.text()).id,
        searchPath: [schema],
      },
    },
  );
  assert.equal(configured.status(), 200, await configured.text());
  await page.reload();

  // A table from the form, with its SQL previewed before it runs.
  await page.getByRole("button", { name: "New table" }).first().click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel("Table name").fill("orders");
  await dialog.getByRole("button", { name: "Add a column" }).first().click();
  await dialog.getByLabel("Column name").nth(1).fill("item");
  await dialog.getByRole("button", { name: "Add a column" }).first().click();
  await dialog.getByLabel("Column name").nth(2).fill("qty");
  await dialog.getByLabel("Column type").nth(2).selectOption("integer");
  await dialog.getByLabel("Column default").nth(2).selectOption("0");
  await dialog.getByRole("button", { name: "Preview SQL" }).click();
  await expect(dialog.getByLabel("Statement")).toContainText(
    `CREATE TABLE "${schema}"."orders"`,
  );
  await expect(dialog.getByLabel("Statement")).toContainText(
    'PRIMARY KEY ("id")',
  );
  await dialog.getByRole("button", { name: "Run it" }).click();
  const tree = page.getByRole("navigation", { name: "Tables" });
  await expect(tree.getByRole("button", { name: "orders" })).toBeVisible();

  // Rows: add, edit.
  await tree.getByRole("button", { name: "orders" }).click();
  await page.getByRole("button", { name: "Add row" }).first().click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^item/).fill("lamp");
  await dialog.getByLabel(/^qty/).fill("2");
  await dialog.getByRole("button", { name: "Add row" }).first().click();
  const rows = page.getByRole("table", { name: "Rows" });
  await expect(rows).toContainText("lamp");
  await page.getByRole("button", { name: "Edit row 1" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(/^qty/).fill("7");
  await dialog.getByRole("button", { name: "Save row" }).click();
  await expect(rows).toContainText("7");
  await shot(page, "data-tables-rows");

  // Structure and the SQL console.
  await page.getByRole("tab", { name: "Structure" }).click();
  await expect(page.getByRole("table", { name: "Columns" })).toContainText(
    "integer",
  );
  await page.getByRole("tab", { name: "SQL" }).click();
  await page
    .getByLabel("Statement")
    .fill("SELECT item, qty * 2 AS doubled FROM orders WHERE qty > $1");
  await page.getByLabel(/^Parameters/).fill("[1]");
  await page.getByRole("button", { name: "Run statement" }).click();
  const result = page.getByRole("table", { name: "Query result" });
  await expect(result).toContainText("doubled");
  await expect(result).toContainText("14");
  await page.getByRole("tab", { name: /History/ }).click();
  await expect(
    page.getByRole("table", { name: "Table history" }),
  ).toContainText(`${schema}.orders`);
  await shot(page, "data-tables-history");

  // Phone width: no sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + "/#Data%20tables");
  await expect(page.getByRole("navigation", { name: "Tables" })).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Data tables overflows on mobile",
  );
  assert.ok(
    !(await page.content()).includes(pg.password || "never-present"),
    "credentials reached the page",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Data tables browser checks passed: choosing the database, a table from the form with its SQL previewed, adding and editing rows, structure, the SQL console with parameters, table history, phone layout.",
  );
} finally {
  await page.request
    .post(base + `/api/workspaces/${workspace}/datatables/query`, {
      headers,
      data: { sql: `DROP SCHEMA "${schema}" CASCADE` },
    })
    .catch(() => {});
  await context.close();
  await browser.close();
  server?.kill();
}
