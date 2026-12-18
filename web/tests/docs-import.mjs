import { chromium, expect as baseExpect } from "@playwright/test";
import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

// Docs DW4 in a browser: upload a wiki archive, read its preview (what will
// be created, what imports as private, what could not be carried over),
// start it, find the pages, download the report, open the Git Sync dialog
// and the space's Export menu, and undo the import. Use a fresh workspace:
// set WMI_BASE_URL and WMI_SETUP_TOKEN; WMI_BROWSER_EXECUTABLE picks the
// browser, and WMI_SHOTS a folder for screenshots.
const expect = baseExpect.configure({ timeout: 20000 });
const base = process.env.WMI_BASE_URL;
const token = process.env.WMI_SETUP_TOKEN;
const shots = process.env.WMI_SHOTS;
if (!base || !token)
  throw new Error(
    "Set WMI_BASE_URL and WMI_SETUP_TOKEN for a disposable test workspace",
  );
if (shots) fs.mkdirSync(shots, { recursive: true });

// zip makes a stored (uncompressed) zip archive of text files.
function zip(files) {
  const crcTable = Array.from({ length: 256 }, (_, n) => {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    return c >>> 0;
  });
  const crc = (b) => {
    let c = 0xffffffff;
    for (const x of b) c = crcTable[(c ^ x) & 0xff] ^ (c >>> 8);
    return (c ^ 0xffffffff) >>> 0;
  };
  const local = [];
  const central = [];
  let offset = 0;
  for (const [name, text] of Object.entries(files)) {
    const data = Buffer.from(text);
    const n = Buffer.from(name);
    const h = Buffer.alloc(30);
    h.writeUInt32LE(0x04034b50, 0);
    h.writeUInt16LE(20, 4);
    h.writeUInt32LE(crc(data), 14);
    h.writeUInt32LE(data.length, 18);
    h.writeUInt32LE(data.length, 22);
    h.writeUInt16LE(n.length, 26);
    local.push(h, n, data);
    const c = Buffer.alloc(46);
    c.writeUInt32LE(0x02014b50, 0);
    c.writeUInt16LE(20, 4);
    c.writeUInt16LE(20, 6);
    c.writeUInt32LE(crc(data), 16);
    c.writeUInt32LE(data.length, 20);
    c.writeUInt32LE(data.length, 24);
    c.writeUInt16LE(n.length, 28);
    c.writeUInt32LE(offset, 42);
    central.push(c, n);
    offset += 30 + n.length + data.length;
  }
  const size = central.reduce((s, b) => s + b.length, 0);
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0);
  end.writeUInt16LE(Object.keys(files).length, 8);
  end.writeUInt16LE(Object.keys(files).length, 10);
  end.writeUInt32LE(size, 12);
  end.writeUInt32LE(offset, 16);
  return Buffer.concat([...local, ...central, end]);
}

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : {}),
});
const context = await browser.newContext({
  viewport: { width: 1280, height: 900 },
  acceptDownloads: true,
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  assert.ok(r.ok(), `${method} ${route}: ${r.status()} ${await r.text()}`);
  const text = await r.text();
  return text ? JSON.parse(text) : null;
}
async function shot(name, target = page) {
  if (shots) await target.screenshot({ path: path.join(shots, name + ".png") });
}

const loginFile = process.env.WMI_LOGIN_FILE;
let login = {
  username: "docs-admin",
  password: crypto.randomBytes(18).toString("base64url"),
};
const again = !!loginFile && fs.existsSync(loginFile);
if (again) login = JSON.parse(fs.readFileSync(loginFile, "utf8"));
else if (loginFile) fs.writeFileSync(loginFile, JSON.stringify(login));
const run = crypto.randomBytes(3).toString("hex");
const archivePath = path.join(
  process.env.WMI_SHOTS || process.cwd(),
  `wiki-${run}.zip`,
);
try {
  if (!again)
    await request("/auth/setup", "POST", { setupToken: token, ...login });
  await request("/auth/login", "POST", login);
  const space = await request("/docs/spaces", "POST", {
    name: "Team Wiki " + run,
    visibility: "internal",
  });
  fs.writeFileSync(
    archivePath,
    zip({
      "en/home.md":
        "---\ntitle: Team Home\ntags: start\n---\nWelcome. See [setup](/en/guide/setup).\n",
      "en/guide/setup.md":
        "---\ntitle: Setup Guide\n---\nInstall the agent, then [go home](/en/home).\n",
      "en/ops/keys.md": "---\ntitle: Old Keys\n---\naws AKIAIOSFODNN7EXAMPLE\n",
      "en/legacy.html":
        '<!--\ntitle: Legacy Page\n-->\n<p>Old text<script>alert(1)</script></p><iframe src="https://example.com"></iframe>',
      "de/home.md": "# Hallo",
    }),
  );

  await page.goto(base + "/#docs/" + space.key);
  await page.getByRole("button", { name: "Import Pages" }).click();
  const dialog = page.getByRole("dialog", { name: /Import into/ });
  await expect(dialog).toBeVisible();
  await dialog.getByRole("button", { name: "New Import" }).click();
  await dialog.locator('input[type="file"]').setInputFiles(archivePath);
  await dialog.getByRole("textbox", { name: "Language" }).fill("en");
  await shot("import-new");
  await dialog.getByRole("button", { name: "Read Source" }).click();
  await expect(dialog.getByText("Ready to Import")).toBeVisible({
    timeout: 60000,
  });
  await expect(
    dialog.getByText("Possible secret:", { exact: false }),
  ).toBeVisible();
  await expect(dialog.getByText(/Removed scripts/)).toBeVisible();
  await expect(dialog.getByText(/other languages/)).toBeVisible();
  assert.ok(
    !(await dialog.textContent()).includes("AKIAIOSFODNN7EXAMPLE"),
    "the preview shows a secret's value",
  );
  await shot("import-preview");

  const [report] = await Promise.all([
    page.waitForEvent("download"),
    dialog.getByRole("link", { name: "Download Report" }).click(),
  ]);
  const csv = fs.readFileSync(await report.path(), "utf8");
  assert.ok(csv.includes("guide/setup"), csv);

  await dialog.getByRole("button", { name: "Start Import" }).click();
  await expect(dialog.getByText("Imported", { exact: true })).toBeVisible({
    timeout: 90000,
  });
  await shot("import-done");
  await dialog.getByRole("button", { name: "All Imports" }).click();
  await dialog.getByRole("button", { name: "Close", exact: true }).click();

  const nav = page.getByRole("navigation", { name: `Pages of ${space.name}` });
  await expect(
    nav.getByRole("link", { name: "Guide", exact: true }),
  ).toBeVisible();
  // The imported page opens at its address, its links pointed here.
  await page.goto(base + "/#docs/" + space.key + "/guide/setup");
  await expect(
    page.getByRole("heading", { name: "Setup Guide" }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: "go home" })).toBeVisible();
  await shot("imported-page");
  // Git Sync and the Export menu.
  await page.getByRole("button", { name: "Git Sync" }).click();
  const git = page.getByRole("dialog", { name: /Git Sync/ });
  await expect(git).toBeVisible();
  await expect(
    git.getByText("Publish Restricted Pages to the Repository"),
  ).toBeVisible();
  await shot("git-sync");
  await git.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("button", { name: "Export Space" }).click();
  const exp = page.getByRole("dialog", { name: `Export ${space.name}` });
  await expect(
    exp.getByRole("link", { name: "Download Markdown Zip" }),
  ).toBeVisible();
  await shot("export-dialog");
  const [md] = await Promise.all([
    page.waitForEvent("download"),
    exp.getByRole("link", { name: "Download Markdown Zip" }).click(),
  ]);
  await exp.getByRole("button", { name: "Close", exact: true }).click();
  assert.ok((await md.suggestedFilename()).endsWith(".zip"));

  // At 390 px.
  const phone = await context.newPage();
  try {
    await phone.setViewportSize({ width: 390, height: 844 });
    await phone.goto(base + "/#docs/" + space.key);
    await phone.getByRole("button", { name: "Import Pages" }).click();
    const d = phone.getByRole("dialog", { name: /Import into/ });
    await d.getByRole("button", { name: /wiki-/ }).first().click();
    await expect(d.getByText("Imported", { exact: true })).toBeVisible();
    await shot("import-phone", phone);
  } finally {
    await phone.close();
  }

  // Undo puts the created pages in the trash.
  const jobs = await request(`/docs/imports?space=${space.id}`);
  await request(`/docs/imports/${jobs[0].id}/undo`, "POST");
  let undone;
  for (let i = 0; i < 90; i++) {
    undone = await request(`/docs/imports/${jobs[0].id}`);
    if (undone.state === "undone") break;
    await page.waitForTimeout(1000);
  }
  assert.equal(undone.state, "undone", JSON.stringify(undone.counts));
  await page.goto(base + "/#docs/" + space.key);
  await page.reload();
  await expect(
    nav.getByRole("link", { name: "Guide", exact: true }),
  ).toHaveCount(0);
  const trash = await request("/docs/trash");
  assert.ok(
    JSON.stringify(trash).includes("Setup Guide"),
    "undone pages are not in the trash",
  );
  assert.deepEqual(errors, []);
  console.log("docs import: ok");
} finally {
  fs.rmSync(archivePath, { force: true });
  await browser.close();
}
