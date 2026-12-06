import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import http from "node:http";
import path from "node:path";
import { fieldLabel } from "./support.mjs";

// Workspace storage against the real server and a stand-in S3 bucket:
// choosing the storage, uploading into a folder, browsing folders,
// downloading, deleting, and the phone layout.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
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

// A path-style S3 bucket "bucket" in memory.
const objects = new Map();
const s3 = http.createServer((req, res) => {
  const url = new URL(req.url, "http://s3");
  const key = decodeURIComponent(url.pathname.replace(/^\/bucket\/?/, ""));
  if (
    req.method === "GET" &&
    !key &&
    url.searchParams.get("list-type") === "2"
  ) {
    const prefix = url.searchParams.get("prefix") ?? "";
    const keys = [...objects.keys()].filter((k) => k.startsWith(prefix)).sort();
    res.end(
      "<ListBucketResult>" +
        keys
          .map(
            (k) =>
              `<Contents><Key>${k}</Key><Size>${objects.get(k).data.length}</Size><LastModified>${new Date().toISOString()}</LastModified></Contents>`,
          )
          .join("") +
        "<IsTruncated>false</IsTruncated></ListBucketResult>",
    );
    return;
  }
  if (req.method === "PUT") {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      objects.set(key, {
        data: Buffer.concat(chunks),
        type: req.headers["content-type"],
      });
      res.end();
    });
    return;
  }
  const o = objects.get(key);
  if (req.method === "DELETE") {
    objects.delete(key);
    res.writeHead(204).end();
    return;
  }
  if (!o) {
    res.writeHead(404).end();
    return;
  }
  res.writeHead(200, {
    "Content-Type": o.type,
    "Content-Length": o.data.length,
  });
  res.end(o.data);
});
await new Promise((r) => s3.listen(0, "127.0.0.1", r));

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
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("st-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-st-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  const workspace = "00000000-0000-4000-8000-000000000001";
  const created = await page.request.post(base + "/api/connection-resources", {
    headers,
    data: {
      workspaceId: workspace,
      name: "files",
      type: "s3",
      value: {
        bucket: "bucket",
        endpoint: `http://127.0.0.1:${s3.address().port}`,
        accessKeyId: "access",
        secretAccessKey: "storage-secret-2026",
        pathStyle: true,
      },
    },
  });
  assert.equal(created.status(), 200, await created.text());

  // Choosing where files go.
  await page.goto(base + "/#Storage");
  await expect(page.getByRole("heading", { name: "Storage" })).toBeVisible();
  await page.getByRole("button", { name: "Choose storage" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("Resource").selectOption({ label: "files · S3" });
  await dialog.getByLabel("Prefix").fill("team");
  await dialog.getByRole("button", { name: "Use this storage" }).click();
  await expect(
    page.getByRole("region", { name: "Where files go" }),
  ).toContainText("team/");
  await expect(page.getByText("No files yet")).toBeVisible();

  // Uploading, into a folder made by the run below.
  await page.getByLabel("Files to upload").setInputFiles({
    name: "report.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("a,b\n1,2\n"),
  });
  await expect(page.getByRole("status")).toContainText("Uploaded 1 file.");
  assert.ok(objects.has("team/report.csv"), "the file reached the bucket");
  const put = await page.request.put(
    base +
      `/api/workspaces/${workspace}/storage/file?key=exports/2026/summary.json`,
    {
      headers: { ...headers, "Content-Type": "application/json" },
      data: '{"ok":true}',
    },
  );
  assert.equal(put.status(), 200, await put.text());
  await page.reload();
  const files = page.getByRole("table", { name: "Files" });
  await expect(files).toContainText("report.csv");
  await expect(files).toContainText("exports/");
  await files.getByRole("button", { name: /exports\// }).click();
  await files.getByRole("button", { name: /2026\// }).click();
  await expect(files).toContainText("summary.json");
  await expect(page.getByRole("navigation", { name: "Folder" })).toContainText(
    "2026",
  );
  await shot(page, "storage-folder");
  const download = await page.request.get(
    base +
      `/api/workspaces/${workspace}/storage/file?key=exports/2026/summary.json`,
  );
  assert.equal(await download.text(), '{"ok":true}');
  assert.match(download.headers()["content-disposition"], /^attachment/);
  await page
    .getByRole("navigation", { name: "Folder" })
    .getByRole("button", { name: "files" })
    .click();
  await page.getByRole("button", { name: "Delete report.csv" }).click();
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Delete file" })
    .click();
  await expect(files).not.toContainText("report.csv");
  assert.ok(!objects.has("team/report.csv"));
  assert.ok(
    !(await page.content()).includes("storage-secret-2026"),
    "credentials reached the page",
  );

  // A file input in a run form uploads to the storage, and a file result
  // is a download link.
  const action = await page.request.post(base + "/api/actions", {
    headers,
    data: {
      workspaceId: workspace,
      name: "echo-file",
      schema: {
        type: "object",
        properties: {
          report: { type: "object", format: "file", title: "Report" },
        },
        required: ["report"],
      },
      script:
        'await Deno.writeTextFile(Deno.env.get("WMI_RESULT")!, JSON.stringify(args.report));\n',
    },
  });
  assert.equal(action.status(), 200, await action.text());
  await page.goto(base + "/#Actions");
  await page
    .getByRole("navigation", { name: "Scripts" })
    .getByRole("button", { name: /echo-file/ })
    .click();
  await page.getByRole("button", { name: "Run deployed" }).click();
  const runDialog = page.locator("dialog", { hasText: "Run echo-file" });
  await runDialog.getByLabel("Report *").setInputFiles({
    name: "input.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("from the form"),
  });
  await expect(runDialog).toContainText("Stored as uploads/");
  await runDialog.getByRole("button", { name: "Run", exact: true }).click();
  const results = page.getByRole("region", { name: "Test results" });
  const link = results.getByRole("link", { name: /uploads\/.*input\.txt/ });
  await expect(link).toBeVisible({ timeout: 60000 });
  const fetched = await page.request.get(
    base + (await link.getAttribute("href")),
  );
  assert.equal(await fetched.text(), "from the form");
  await shot(page, "storage-file-result");

  // Phone width: no sideways scrolling.
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(base + "/#Storage");
  await expect(page.getByRole("table", { name: "Files" })).toBeVisible();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Storage overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Storage browser checks passed: choosing the storage, uploading, folders, downloads as attachments, deleting, phone layout.",
  );
} finally {
  await context.close();
  await browser.close();
  s3.close();
  server?.kill();
}
