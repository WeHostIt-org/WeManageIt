import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import http from "node:http";
import os from "node:os";
import path from "node:path";
import { mkdtemp, writeFile, mkdir } from "node:fs/promises";
import { fieldLabel, createWorkspace } from "./support.mjs";

// dbt projects, macro libraries and DuckLake settings against the real
// server, a real worker and a real PostgreSQL: a folder is imported, dbt
// reads its graph on the worker, a build fills it with results, a failing
// test shows on its model, its SQL is edited and the graph refreshed.
// dbt comes from the worker's Python, or is installed by the first run.
const base = process.env.WMI_BASE_URL;
const database = process.env.TEST_DATABASE_URL;
const workerPath = process.env.WMI_WORKER_EXECUTABLE;
if (!base || !database || !workerPath)
  throw new Error(
    "Set WMI_BASE_URL, TEST_DATABASE_URL and WMI_WORKER_EXECUTABLE",
  );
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
const page = await browser.newPage({ viewport: { width: 1440, height: 1000 } });
page.setDefaultTimeout(15000);
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
const shot = (name) =>
  process.env.WMI_SCREENSHOT_DIR &&
  page.screenshot({
    path: path.join(process.env.WMI_SCREENSHOT_DIR, `dbt-${name}.png`),
    fullPage: true,
  });
async function call(url, data, method = "POST") {
  const res = await page.request.fetch(base + url, { method, headers, data });
  assert.ok(res.ok(), url + ": " + (await res.text()));
  return res.json();
}
// An empty bucket, for the workspace's storage.
const bucket = http.createServer((_, res) => {
  res.setHeader("Content-Type", "application/xml");
  res.end(
    '<?xml version="1.0"?><ListBucketResult><Name>b</Name><IsTruncated>false</IsTruncated></ListBucketResult>',
  );
});
await new Promise((done) => bucket.listen(0, "127.0.0.1", done));
const mark = Date.now().toString(36);
const raw = "dbtui_raw_" + mark,
  out = "dbtui_out_" + mark,
  lake = "dbtui_lake_" + mark;
let worker, workspace;
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("dbt-admin");
  await page.getByLabel(fieldLabel("Password")).fill("browser-dbt-pass-2026");
  await createWorkspace(page);
  workspace = (await call("/api/workspaces", undefined, "GET"))[0].id;
  const pg = new URL(database);
  const resource = await call("/api/connection-resources", {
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
  const tables = `/api/workspaces/${workspace}/datatables`;
  await call(
    tables,
    { resourceId: resource.id, searchPath: ["public"] },
    "PUT",
  );
  await call(tables + "/change", { action: "create_schema", schema: raw });
  await call(tables, { resourceId: resource.id, searchPath: [raw] }, "PUT");
  for (const sql of [
    "CREATE TABLE orders(id integer, region text, total numeric)",
    "INSERT INTO orders VALUES (1,'EU',10.5),(2,'US',4),(3,NULL,7)",
  ])
    await call(tables + "/query", { sql });

  // A worker takes runs tagged data.
  await call("/api/worker-groups", {
    name: "data",
    tags: ["data"],
    concurrency: 1,
  });
  const group = await call("/api/worker-groups/data/token");
  const dir = await mkdtemp(path.join(os.tmpdir(), "wmi-dbt-"));
  worker = spawn(workerPath, ["--name", "w1"], {
    env: {
      ...process.env,
      WMI_URL: base,
      WMI_WORKER_TOKEN: group.token,
      WMI_WORKER_DIR: dir,
      WMI_WORKER_SECRET_FILE: path.join(dir, "worker.secret"),
    },
    stdio: "ignore",
  });

  // Importing a folder.
  const project = path.join(dir, "shop");
  for (const [name, body] of Object.entries({
    "dbt_project.yml":
      'name: shop\nversion: "1.0"\nprofile: shop\nmodel-paths: [models]\nseed-paths: [seeds]\n',
    "seeds/seed_regions.csv": "code,region\neu,Europe\nus,America\n",
    "models/schema.yml": `version: 2
sources:
  - name: raw
    schema: ${raw}
    tables: [{name: orders}]
models:
  - name: stg_orders
    description: Orders with a clean region.
    columns: [{name: id, data_tests: [unique]}]
  - name: fct_sales
    columns: [{name: region, data_tests: [not_null]}]
`,
    "models/stg_orders.sql":
      "select id, lower(region) as code, total from {{ source('raw','orders') }}",
    "models/dim_regions.sql":
      "{{ config(materialized='table') }}\nselect code, region from {{ ref('seed_regions') }}",
    "models/fct_sales.sql":
      "{{ config(materialized='table') }}\nselect r.region, sum(o.total) as total\nfrom {{ ref('stg_orders') }} o\nleft join {{ ref('dim_regions') }} r using (code)\ngroup by 1",
    "target/manifest.json": "{}",
  })) {
    await mkdir(path.dirname(path.join(project, name)), { recursive: true });
    await writeFile(path.join(project, name), body);
  }
  await page.goto(base + "/#Pipelines");
  await page.getByRole("tab", { name: "dbt Projects" }).click();
  await expect(page.getByText("No dbt Projects Yet")).toBeVisible();
  await page.getByRole("button", { name: "Import dbt Project" }).click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("shop-analytics");
  await dialog.getByLabel("Files Come From").selectOption("files");
  await dialog.locator('input[type="file"]').setInputFiles(project);
  await expect(dialog.getByText("6 files, ready to upload.")).toBeVisible();
  await expect(dialog.getByLabel(fieldLabel("Database"))).toHaveValue(
    "warehouse",
  );
  await dialog.getByLabel(fieldLabel("Schema")).fill(out);
  await dialog.getByLabel(fieldLabel("Runs On")).selectOption("tag");
  await dialog.getByLabel(fieldLabel("Worker Tag")).selectOption("data");
  await shot("import");
  await dialog.getByRole("button", { name: "Import Project" }).click();
  const graph = page.getByRole("group", { name: "dbt model graph" });
  await expect(graph.getByRole("button", { name: /fct_sales/ })).toBeVisible({
    timeout: 90000,
  });
  await expect(graph.getByRole("button")).toHaveCount(5);

  // Building it: the missing region fails its test, on the model.
  await page.getByRole("button", { name: "Build", exact: true }).click();
  const sales = graph.getByRole("button", { name: /fct_sales/ });
  await expect(sales).toContainText("1 test failed", { timeout: 60000 });
  await expect(graph.getByRole("button", { name: /stg_orders/ })).toContainText(
    "Built in",
  );
  await sales.click();
  await expect(
    page.getByText(/not_null_fct_sales_region failed, 1 row/),
  ).toBeVisible();
  await shot("graph");
  const runs = page.getByRole("table", { name: "dbt runs" });
  await expect(runs).toContainText("5 passed, 1 failed");
  await runs.getByRole("button", { name: "dbt build" }).click();
  dialog = page.getByRole("dialog");
  await expect(
    dialog.getByRole("table", { name: "What the run did" }),
  ).toContainText("not_null_fct_sales_region");
  await expect(dialog.getByText(/Finished running/)).toBeVisible();
  await shot("run");
  await dialog.getByRole("button", { name: "Close" }).first().click();

  // Editing its SQL and refreshing the graph from the editor.
  await page.getByRole("button", { name: "Edit SQL" }).click();
  dialog = page.getByRole("dialog");
  const editor = dialog.locator(".monaco-editor").first();
  await editor.click();
  await page.keyboard.press("Control+A");
  await page.keyboard.insertText(
    "{{ config(materialized='table') }}\nselect r.region, sum(o.total) as total\nfrom {{ ref('stg_orders') }} o\njoin {{ ref('dim_regions') }} r using (code)\ngroup by 1",
  );
  // The editor closes brackets by itself: drop what it added at the end.
  await page.keyboard.press("Control+Shift+End");
  await page.keyboard.press("Delete");
  await shot("editor");
  await dialog.getByRole("button", { name: "Save and Refresh Graph" }).click();
  await expect(page.getByText("dbt is running…")).toBeVisible();
  await expect(page.getByText("dbt is running…")).toBeHidden({
    timeout: 60000,
  });
  await expect(page.getByText("6, 1 changed here")).toBeVisible();
  await page.getByRole("button", { name: "Build This and Downstream" }).click();
  await expect(sales).toContainText("Built in", { timeout: 60000 });
  await expect(runs).toContainText("dbt build -s fct_sales+");
  await expect(runs).toContainText("2 passed");

  // A macro library.
  await page.getByRole("tab", { name: "Macro Libraries" }).click();
  await page.getByRole("button", { name: "New Library" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("time_helpers");
  await dialog
    .getByLabel(fieldLabel("Description"))
    .fill("Days and newest rows");
  await dialog.locator(".monaco-editor").first().waitFor();
  await shot("macros-edit");
  await dialog.getByRole("button", { name: "Save Library" }).click();
  const libraries = page.getByRole("table", { name: "Macro libraries" });
  await expect(libraries).toContainText("bucket_day");
  await expect(libraries).toContainText("-- @use time_helpers");
  await shot("macros");

  // DuckLake needs the storage first.
  await page.getByRole("tab", { name: "Pipelines", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "Turn On DuckLake" }),
  ).toBeDisabled();
  const stored = await call("/api/connection-resources", {
    workspaceId: workspace,
    name: "bucket",
    type: "s3",
    value: {
      bucket: "b",
      endpoint: `http://127.0.0.1:${bucket.address().port}`,
      accessKeyId: "a",
      secretAccessKey: "s",
      pathStyle: true,
    },
  });
  await call(
    `/api/workspaces/${workspace}/storage`,
    { resourceId: stored.id },
    "PUT",
  );
  await page.reload();
  await page.getByRole("button", { name: "Turn On DuckLake" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Catalog Schema")).fill(lake);
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(page.getByText("Storage: lake, 0 B")).toBeVisible();
  await shot("ducklake");

  // Phone width: no sideways scrolling of the page.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "dbt Projects" }).click();
  await expect(graph).toBeVisible();
  await shot("mobile");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "dbt Projects overflows on a phone",
  );
  assert.deepEqual(errors, []);
  console.log("dbt-projects: ok");
} catch (e) {
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await page.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT });
  throw e;
} finally {
  if (workspace)
    for (const schema of [out, lake, raw])
      await page.request
        .post(base + `/api/workspaces/${workspace}/datatables/query`, {
          headers,
          data: { sql: `DROP SCHEMA IF EXISTS "${schema}" CASCADE` },
        })
        .catch(() => {});
  worker?.kill();
  bucket.close();
  await browser.close();
  server?.kill();
}
