import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import path from "node:path";
import { fieldLabel, createWorkspace } from "./support.mjs";

// Pipelines against the real server and a real PostgreSQL database
// (TEST_DATABASE_URL): creating a pipeline for a folder of SQL models,
// the graph, running it, the model inspector (tests, lineage), versions,
// measures, the run's steps and the phone layout.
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
const schema = "pipes_" + Date.now().toString(36);
const workspace = "00000000-0000-4000-8000-000000000001";
const post = async (url, data, method = "post") => {
  const r = await page.request[method](base + url, { headers, data });
  assert.equal(r.status(), 200, await r.text());
  return JSON.parse(await r.text());
};
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("pl-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-pl-password-2026");
  await createWorkspace(page);

  // A data tables database with two source tables, and a folder of models.
  const pg = new URL(database);
  const resource = await post("/api/connection-resources", {
    workspaceId: workspace,
    name: "warehouse",
    type: "postgresql",
    value: {
      host: pg.hostname,
      port: Number(pg.port || 5432),
      user: decodeURIComponent(pg.username),
      password: decodeURIComponent(pg.password) || "unused",
      dbname: pg.pathname.slice(1),
      sslmode: "disable",
    },
  });
  await post(
    `/api/workspaces/${workspace}/datatables`,
    { resourceId: resource.id, searchPath: ["public"] },
    "put",
  );
  await post(`/api/workspaces/${workspace}/datatables/change`, {
    action: "create_schema",
    schema,
  });
  await post(
    `/api/workspaces/${workspace}/datatables`,
    { resourceId: resource.id, searchPath: [schema] },
    "put",
  );
  for (const sql of [
    "CREATE TABLE customers(id integer PRIMARY KEY, region text)",
    "INSERT INTO customers VALUES (1,'eu'),(2,'us'),(3,'eu')",
    "CREATE TABLE orders(id serial PRIMARY KEY, customer_id integer, total numeric)",
    "INSERT INTO orders(customer_id,total) VALUES (1,10),(2,5),(3,7),(1,3)",
  ])
    await post(`/api/workspaces/${workspace}/datatables/query`, { sql });
  const folder = await post(`/api/workspaces/${workspace}/folders`, {
    name: "models",
  });
  const model = async (name, script, runtime = "sql") => {
    const a = await post("/api/actions", {
      workspaceId: workspace,
      name,
      runtime,
      settings:
        runtime === "sql"
          ? { dialect: "postgresql", connection: "$res:warehouse" }
          : {},
      script,
    });
    await post(
      `/api/workspaces/${workspace}/items/action/${a.id}/folder`,
      { folderId: folder.id },
      "put",
    );
  };
  await model(
    "customer_totals",
    `-- @model customer_totals
-- @materialize merge key=customer_id
-- @test unique customer_id
SELECT c.id AS customer_id, c.region, sum(o.total) AS total FROM orders o JOIN customers c ON c.id = o.customer_id GROUP BY 1, 2`,
  );
  await model(
    "region_totals",
    `-- @model region_totals
-- @test accepted_values region: eu, us
-- @freshness 1h
SELECT region, sum(total) AS total FROM customer_totals GROUP BY region`,
  );

  // Creating the pipeline from the page, with a measure.
  await page.goto(base + "/#Pipelines");
  await expect(page.getByText("No Pipelines Yet")).toBeVisible();
  await page.getByRole("button", { name: "New Pipeline" }).first().click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Sales");
  await dialog
    .getByLabel(fieldLabel("Models folder"))
    .selectOption({ label: "models" });
  await dialog.getByLabel(/^Semantic layer/).fill(
    JSON.stringify({
      measures: [
        {
          name: "revenue",
          model: `${schema}.region_totals`,
          sql: "sum(total)",
        },
      ],
      dimensions: [
        { name: "region", model: `${schema}.region_totals`, column: "region" },
      ],
    }),
  );
  await dialog.getByRole("button", { name: "Create Pipeline" }).first().click();
  const graph = page.getByRole("group", { name: "Pipeline graph" });
  await expect(
    graph.getByRole("button", { name: /region_totals/ }),
  ).toBeVisible();
  await expect(graph.getByRole("button", { name: /orders/ })).toBeDisabled();
  await expect(graph).toContainText("Not built yet");

  // Running it builds both models in order.
  await page.getByRole("button", { name: "Run Pipeline" }).first().click();
  await expect(page.getByText("The run succeeded")).toBeVisible({
    timeout: 60000,
  });
  await expect(
    graph.getByRole("button", { name: /region_totals/ }),
  ).toContainText("Fresh");
  await shot(page, "pipelines-graph");

  // The inspector: tests and column lineage.
  await graph.getByRole("button", { name: /customer_totals/ }).click();
  await expect(page.getByText("unique customer_id")).toBeVisible();
  const lineage = page.getByRole("table", { name: "Column lineage" });
  await expect(lineage).toContainText("customers.region");
  await shot(page, "pipelines-inspector");

  // Versions: a second run makes v2; rolling back to v1 publishes v3.
  await page.getByRole("button", { name: "Run With Downstream" }).click();
  await expect(
    page.getByRole("table", { name: "Runs" }).getByRole("row"),
  ).toHaveCount(3, { timeout: 60000 });
  await expect(page.getByText("The run succeeded")).toBeVisible({
    timeout: 60000,
  });
  await page
    .getByRole("main")
    .getByRole("button", { name: "Versions" })
    .click();
  dialog = page.getByRole("dialog");
  const versions = dialog.getByRole("table", { name: "Versions" });
  await expect(versions).toContainText("v2");
  await versions
    .getByRole("row", { name: /v1/ })
    .getByRole("button", { name: "View Rows" })
    .click();
  await expect(
    dialog.getByRole("table", { name: "Rows of version 1" }),
  ).toContainText("eu");
  await versions
    .getByRole("row", { name: /v1/ })
    .getByRole("button", { name: "Roll Back" })
    .click();
  await expect(versions).toContainText("v3");
  await shot(page, "pipelines-versions");
  await dialog.getByRole("button", { name: "Close" }).click();

  // Measures by dimension.
  await page.getByLabel(/^revenue/).check();
  await page.getByLabel(fieldLabel("region")).check();
  await page.getByRole("button", { name: "Show Measures" }).click();
  const measures = page.getByRole("table", { name: "Measures" });
  await expect(measures).toContainText("20");
  await expect(measures).toContainText("5");

  // The run's steps.
  const runs = page.getByRole("table", { name: "Runs" });
  await runs.getByRole("button").last().click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("table", { name: "Run steps" })).toContainText(
    "region_totals",
  );
  await shot(page, "pipelines-run");
  await dialog.getByRole("button", { name: "Close" }).click();

  // A DuckDB script in the folder is a model too, and says so.
  await model(
    "region_ranks",
    `-- @model region_ranks
-- @materialize append
SELECT region, row_number() OVER (ORDER BY total DESC) AS place FROM region_totals`,
    "duckdb",
  );
  await page.reload();
  await expect(
    graph.getByRole("button", { name: /region_ranks/ }),
  ).toContainText("DuckDB, append");

  // Phone width: no sideways scrolling of the page.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + "/#Pipelines");
  await expect(graph).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Pipelines overflows on mobile",
  );
  await shot(page, "pipelines-mobile");
  assert.deepEqual(errors, []);
  console.log(
    "Pipelines browser checks passed: creating a pipeline, the graph, runs, the inspector with tests and lineage, versions and rollback, measures, run steps, phone layout.",
  );
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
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
