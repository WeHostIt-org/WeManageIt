import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel } from "./support.mjs";

// Files in Flow items against the real server: the Files view in node
// details with an image, CSV and JSON preview and downloads, file chips in
// the Schema and Table views, Settings → Flows (Binary Data and Private
// Hosts, saved and live-updated), a Form with a file field, and the phone
// layout.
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
const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1600, height: 1100 },
  acceptDownloads: true,
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const headers = { "X-WMI-Request": "1" };
async function shot(name) {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir) await page.screenshot({ path: `${dir}/files-${name}.png` });
}
async function call(path, data, method = "POST") {
  const res = await page.request.fetch(base + path, { method, headers, data });
  assert.ok(res.ok(), path + ": " + (await res.text()));
  return res.json();
}
const nav = (name) =>
  page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name, exact: true })
    .click();
const node = (id) => page.locator(`.react-flow__node[data-id="${id}"]`);
const panel = () => page.locator(".nd-panel");
const tab = (name) =>
  panel()
    .getByRole("tablist", { name: "Node details" })
    .getByRole("tab", { name, exact: true });
const views = () => panel().getByRole("group", { name: "Item view" });

// A 2×2 PNG.
const png =
  "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAFklEQVR4nGP8z8DAwMDAxMDAwMDAAAANHQEDasKb6QAAAABJRU5ErkJggg==";
const n = (id, name, type, x, y, parameters) => ({
  id,
  name,
  type,
  position: [x, y],
  parameters,
  settings: {},
});
const graph = {
  nodes: [
    n("start", "Start", "trigger.manual", 0, 0),
    n("make", "Make Files", "core.code", 280, 0, {
      code: `return [{json: {host: "web01"}, binary: {
  chart: $files.write("chart.png", "${png}", "image/png", "base64"),
  report: $files.write("report.csv", "host,cpu\\nweb01,41.5\\ndb01,7\\n", "text/csv"),
  data: $files.write("data.json", JSON.stringify({ok: true, hosts: 2}), "application/json"),
  archive: $files.write("blob.bin", "AAEC", "application/octet-stream", "base64"),
}}];`,
    }),
    n("zip", "Zip", "core.compress", 560, 0, {
      format: "zip",
      archiveName: "files.zip",
    }),
  ],
  edges: [
    { id: "e1", source: "start", target: "make" },
    { id: "e2", source: "make", target: "zip" },
  ],
  settings: {},
};
const formGraph = {
  nodes: [
    n("form", "Upload Form", "trigger.form", 0, 0, {
      path: "/upload-report",
      title: "Upload a Report",
      form: {
        type: "object",
        required: ["team", "report"],
        properties: {
          team: { type: "string", title: "Team" },
          pages: { type: "integer", title: "Pages" },
          report: {
            type: "object",
            format: "file",
            title: "Report",
            description: "A CSV file.",
          },
        },
      },
    }),
    n("rows", "Rows", "core.extractFromFile", 280, 0, {
      format: "csv",
      binaryProperty: "report",
    }),
  ],
  edges: [{ id: "e1", source: "form", target: "rows" }],
  settings: {},
};

try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("files-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-files-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();
  await call("/api/flows", { name: "files", kind: "graph", graph });
  const form = await call("/api/flows", {
    name: "upload",
    kind: "graph",
    graph: formGraph,
  });

  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Automation/ })
    .click();
  await nav("Flows");
  await page.getByRole("button", { name: /^files/ }).click();

  // Run to Here makes the files; the Output shows a Files view.
  await node("zip").click();
  await panel().getByRole("button", { name: "More ways to run" }).click();
  await panel()
    .getByRole("menuitem", { name: /^Run to Here/ })
    .click();
  const inputs = page.getByRole("dialog", { name: /^Run to / });
  if (await inputs.isVisible().catch(() => false))
    await inputs.getByRole("button", { name: "Test", exact: true }).click();
  await expect(panel().locator(".nd-pill")).toContainText("1 item", {
    timeout: 30000,
  });
  await panel().getByRole("button", { name: "Close node details" }).click();
  await node("make").click();
  await tab("Output").click();
  await expect(
    views().getByRole("button", { name: "Files · 4" }),
  ).toBeVisible();

  // Schema shows the item's files as chips; one opens the Files view.
  const chips = panel().getByLabel("The item's files");
  await expect(chips.getByRole("button")).toHaveCount(4);
  await chips.getByRole("button", { name: /^chart/ }).click();
  await expect(
    views().getByRole("button", { name: "Files · 4" }),
  ).toHaveAttribute("aria-pressed", "true");
  const list = panel().getByRole("list", { name: "Files" });
  await expect(list.getByRole("button")).toHaveCount(4);

  // The image previews as an image.
  await list.getByRole("button", { name: /^chart\.png/ }).click();
  const img = panel().getByRole("img", { name: "chart.png" });
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((el) => el.naturalWidth)).toBe(2);
  await shot("image");

  // CSV as a table, JSON formatted, and others by their details.
  await list.getByRole("button", { name: /^report\.csv/ }).click();
  const preview = panel().getByRole("region", {
    name: "Preview of report.csv",
  });
  await expect(preview.locator("th")).toHaveText(["host", "cpu"]);
  await expect(preview.locator("tbody tr")).toHaveCount(2);
  await expect(preview.locator("tbody tr").first()).toContainText("web01");
  await list.getByRole("button", { name: /^data\.json/ }).click();
  await expect(panel().getByLabel("File contents")).toContainText('"hosts": 2');
  await list.getByRole("button", { name: /^blob\.bin/ }).click();
  await expect(
    panel().getByText("There is no preview for this type of file."),
  ).toBeVisible();

  // Download saves the file as it is.
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    panel().getByRole("link", { name: "Download" }).click(),
  ]);
  assert.equal(download.suggestedFilename(), "blob.bin");
  const stream = await download.createReadStream();
  const chunks = [];
  for await (const c of stream) chunks.push(c);
  assert.deepEqual([...Buffer.concat(chunks)], [0, 1, 2]);

  // Table: a Files column of chips.
  await views().getByRole("button", { name: "Table" }).click();
  await expect(panel().locator(".nd-table th").last()).toHaveText("Files");
  await expect(panel().locator(".nd-table td .nd-chip")).toHaveCount(4);

  // The zip's output is one archive.
  await panel().getByRole("button", { name: "Close node details" }).click();
  await node("zip").click();
  await tab("Output").click();
  await views().getByRole("button", { name: "Files · 1" }).click();
  await expect(
    panel().getByRole("region", { name: "Preview of files.zip" }),
  ).toContainText("application/zip");
  await shot("zip");

  // Phone: the Files view stacks without overflowing.
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(
    views().getByRole("button", { name: "Files · 1" }),
  ).toBeVisible();
  await shot("phone");
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "The Files view overflows on a phone",
  );
  await page.setViewportSize({ width: 1600, height: 1100 });

  // Settings → Flows: Binary Data and Private Hosts.
  await page.evaluate(() => (location.hash = "settings/flows"));
  const binary = page.getByRole("region", { name: "Binary Data" });
  await expect(binary.locator("dd", { hasText: "Core's disk" })).toBeVisible();
  await expect(binary.getByLabel("Largest file (MiB)")).toHaveValue("256");
  await binary.getByLabel("Largest file (MiB)").fill("64");
  await binary.getByRole("button", { name: "Test Store" }).click();
  await expect(binary.locator("p[role=status]")).toContainText(
    "Wrote, read back and removed a test file",
  );
  await binary.getByRole("button", { name: "Save", exact: true }).click();
  await expect(binary.locator("p[role=status]")).toContainText("Saved.");
  // S3 needs a Backup Repository first.
  await binary.getByRole("button", { name: "S3 Backup Repository" }).click();
  await expect(
    binary.getByText("Add a Backup Repository of kind S3 first"),
  ).toBeVisible();
  await expect(
    binary.getByRole("button", { name: "Save", exact: true }),
  ).toBeDisabled();
  await binary.getByRole("button", { name: "Core's Disk" }).click();

  const hosts = page.getByRole("region", { name: "Private Hosts" });
  await hosts.getByLabel("Allowed private hosts").fill("grafana.internal");
  await hosts.getByRole("button", { name: "Save", exact: true }).click();
  await expect(hosts.locator("p[role=status]")).toContainText("Saved.");
  // Saving one card keeps the other's settings.
  const saved = await call("/api/flows/settings", undefined, "GET");
  assert.deepEqual(saved.privateHosts, ["grafana.internal"]);
  assert.equal(saved.binary.maxFileMiB, 64);
  // A change elsewhere shows without reloading.
  await call(
    "/api/flows/settings",
    {
      privateHosts: ["grafana.internal", "10.0.0.12"],
      binary: { store: "local", maxFileMiB: 128 },
    },
    "PUT",
  );
  await expect(hosts.getByLabel("Allowed private hosts")).toHaveValue(
    "grafana.internal\n10.0.0.12",
    { timeout: 20000 },
  );
  await expect(binary.getByLabel("Largest file (MiB)")).toHaveValue("128", {
    timeout: 20000,
  });
  await shot("settings");

  // A Form with a file field sends it with the other fields.
  const visitor = await context.newPage();
  visitor.on("pageerror", (e) => errors.push(e.message));
  await visitor.goto(base + "/form/upload-report");
  await visitor
    .getByRole("heading", { name: "Upload a Report", exact: true })
    .waitFor();
  const submit = visitor.getByRole("button", { name: "Submit" });
  await visitor.getByLabel(fieldLabel("Team *")).fill("Platform");
  await visitor.getByLabel(fieldLabel("Pages")).fill("3");
  await expect(submit).toBeDisabled();
  await visitor.getByLabel("Report (required)").setInputFiles({
    name: "weekly.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("host,cpu\nweb01,41.5\n"),
  });
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect(
    visitor.getByText("Thank you; your response was sent."),
  ).toBeVisible();
  await visitor.close();
  // The run got the typed fields and the file, and read it.
  let job;
  for (let i = 0; i < 100 && !job; i++) {
    const [run] = await call(`/api/flows/${form.id}/runs`, undefined, "GET");
    if (run?.state === "succeeded") job = run.jobId;
    else await new Promise((r) => setTimeout(r, 300));
  }
  assert.ok(job, "the form's run did not succeed");
  const rows = await call(`/api/flow-runs/${job}/nodes/rows`, undefined, "GET");
  assert.equal(rows.items[0].json.host, "web01");
  const start = await call(
    `/api/flow-runs/${job}/nodes/form`,
    undefined,
    "GET",
  );
  assert.equal(start.items[0].json.team, "Platform");
  assert.equal(start.items[0].json.pages, 3);
  assert.equal(start.items[0].binary.report.fileName, "weekly.csv");

  assert.deepEqual(errors, []);
  console.log(
    "Files browser checks passed: the Files view with image, CSV, JSON and other previews, downloads, file chips in Schema and Table, Settings → Flows saved and live-updated, a Form with a file field, and the phone layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
