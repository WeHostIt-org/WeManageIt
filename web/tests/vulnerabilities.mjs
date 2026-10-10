import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";

// The Vulnerabilities page. The real server shows a missing scanner; the
// findings, SBOMs and advisory data after that are fixtures, since scans are
// covered by Go tests.
const base = process.env.WMI_BASE_URL;
if (!base) throw new Error("Set WMI_BASE_URL for a disposable test workspace");
let server;
let token = process.env.WMI_SETUP_TOKEN;
if (process.env.WMI_SERVER_EXECUTABLE) {
  server = spawn(process.env.WMI_SERVER_EXECUTABLE, [], {
    env: { ...process.env, TRIVY_BINARY: "trivy-not-installed" },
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
  viewport: { width: 1440, height: 1000 },
});
const page = await context.newPage();
const errors = [];
page.on("pageerror", (e) => errors.push(e.message));
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
const navigation = () =>
  page.getByRole("navigation", { name: "Main navigation", exact: true });
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel("Username", { exact: true }).fill("vuln-admin");
  await page
    .getByLabel("Password", { exact: true })
    .fill("browser-vuln-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).click();
  await page.getByRole("heading", { name: "Overview", exact: true }).waitFor();

  // Without Trivy, the page says so instead of showing zero findings.
  await navigation().getByRole("button", { name: "Vulnerabilities" }).click();
  await expect(page.getByRole("alert")).toContainText("No scanner");
  await expect(page.getByRole("alert")).toContainText("Trivy is not installed");

  const shop = {
    id: "22222222-3333-4444-8555-666666666666",
    name: "shop",
    endpoint: "https://shop:2376",
    tags: [],
    hasTLS: true,
    kind: "docker",
  };
  await page.route(/\/api\/environments$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    json(route, [shop]);
  });
  const db = {
    version: "2",
    updatedAt: "2026-10-01T06:00:00Z",
    nextUpdate: "2026-10-02T06:00:00Z",
    downloadedAt: "2026-10-01T07:00:00Z",
    source: "Trivy's default",
  };
  const image = {
    id: "a1",
    kind: "image",
    identity: "sha256:" + "a".repeat(64),
    platform: "linux/amd64",
    name: "ghcr.io/team/web:1",
    digests: [],
    format: "cyclonedx",
    generator: "trivy 0.74.0",
    components: 120,
    os: "debian 12.1",
    coverage: "supported",
    notes: [],
    ecosystems: ["debian"],
    lastScan: {
      id: "s1",
      jobId: "",
      scannerVersion: "0.74.0",
      db,
      status: "stale",
      error: "",
      findings: 2,
      new: 1,
      resolved: 0,
      at: "2026-10-09T06:00:00Z",
    },
    open: { HIGH: 1, LOW: 1 },
    resources: [
      {
        environmentId: shop.id,
        environment: "shop",
        kind: "container",
        name: "shop-web-1",
        reference: "ghcr.io/team/web:1",
      },
    ],
  };
  const gentoo = {
    ...image,
    id: "a2",
    identity: "sha256:" + "b".repeat(64),
    name: "gentoo/stage3:latest",
    os: "gentoo 2.17",
    coverage: "unsupported",
    notes: [
      "Trivy has no advisories for gentoo 2.17; its packages were not checked",
    ],
    lastScan: { ...image.lastScan, status: "unsupported", findings: 0 },
    open: {},
    resources: [],
  };
  let settings = {
    autoScan: true,
    scope: "containers",
    maxAgeHours: 72,
    autoRefresh: true,
    dbRepository: "",
    version: 1,
  };
  const finding = {
    id: "f1",
    advisory: "CVE-2023-5363",
    aliases: ["DSA-5532-1"],
    package: "libssl3",
    ecosystem: "debian",
    purl: "pkg:deb/debian/libssl3@3.0.9-1",
    installed: "3.0.9-1",
    fixed: "3.0.11-1~deb12u2",
    status: "fixed",
    severity: "HIGH",
    score: 7.5,
    title: "openssl: incorrect cipher key and IV length processing",
    url: "https://avd.aquasec.com/nvd/cve-2023-5363",
    source: "Debian Security Tracker",
    sourceUrl:
      "https://salsa.debian.org/security-tracker-team/security-tracker",
    scanners: ["trivy"],
    uncertain: "",
    disputed: false,
    disputeNote: "",
    firstSeen: "2026-10-01T06:00:00Z",
    lastSeen: "2026-10-09T06:00:00Z",
    resolvedAt: null,
    artifact: {
      id: "a1",
      kind: "image",
      name: image.name,
      platform: "linux/amd64",
      os: "debian 12.1",
    },
    resources: image.resources,
  };
  const temp = {
    ...finding,
    id: "f2",
    advisory: "TEMP-0841856-B18BAF",
    aliases: [],
    package: "bash",
    installed: "5.2.15-2+b2",
    fixed: "",
    status: "affected",
    severity: "LOW",
    score: 0,
    title: "",
    uncertain: "Provisional identifier: no CVE has been assigned yet",
  };
  const queries = [];
  let disputed = null;
  let savedSettings = null;
  let scanned = null;
  let uploaded = 0;
  await page.route(/\/api\/vulnerabilities(\/.*)?(\?.*)?$/, async (route) => {
    const req = route.request();
    const url = new URL(req.url());
    const path = url.pathname;
    if (path === "/api/vulnerabilities")
      return json(route, {
        settings,
        database: {
          scanner: "trivy",
          adapter: "trivy/1",
          installed: true,
          version: "0.74.0",
          db,
          stale: true,
          origin: "Downloaded from Trivy's default",
          refreshedAt: db.downloadedAt,
        },
        open: { HIGH: 1, LOW: 1 },
        uncertain: 1,
        disputed: 0,
        artifacts: [image, gentoo],
      });
    if (path === "/api/vulnerabilities/findings") {
      queries.push(Object.fromEntries(url.searchParams));
      const items =
        url.searchParams.get("severity") === "HIGH"
          ? [finding]
          : [finding, temp];
      return json(route, { items, total: items.length });
    }
    if (path === "/api/vulnerabilities/findings/f2")
      return json(route, {
        ...temp,
        evidence: {
          trivy: {
            version: "0.74.0",
            adapter: "trivy/1",
            db,
            status: "affected",
            fixed: "",
            severity: "LOW",
            source: "Debian Security Tracker",
            seenAt: "2026-10-09T06:00:00Z",
          },
        },
        events: [
          {
            at: "2026-10-01T06:00:00Z",
            kind: "detected",
            detail: "Reported by trivy 0.74.0",
            actor: "",
          },
        ],
      });
    if (path === "/api/vulnerabilities/findings/f2/dispute") {
      disputed = JSON.parse(req.postData());
      return json(route, { ok: true });
    }
    if (path === "/api/vulnerabilities/settings") {
      savedSettings = JSON.parse(req.postData());
      settings = { ...savedSettings, version: 2 };
      return json(route, settings);
    }
    if (path === "/api/vulnerabilities/scan") {
      scanned = JSON.parse(req.postData());
      return json(route, { id: "j1", state: "pending" }, 202);
    }
    if (path === "/api/vulnerabilities/database") {
      uploaded = (req.postDataBuffer() ?? Buffer.alloc(0)).length;
      return json(route, { id: "j2", state: "pending" }, 202);
    }
    return json(route, { error: "unexpected " + path }, 404);
  });
  await page.route(/\/api\/jobs\/j[12]$/, (route) =>
    json(route, {
      id: "j1",
      kind: "vulnerability.scan",
      resource: "vulnerability-scan:x",
      label: "Scan shop for vulnerabilities",
      actor: "vuln-admin",
      state: "running",
      createdAt: new Date().toISOString(),
      output: "Scanning shop.\n",
    }),
  );
  await page.reload();
  await navigation().getByRole("button", { name: "Vulnerabilities" }).click();

  // Summary, stale data and unsupported SBOMs stand out.
  const summary = page.getByRole("region", { name: "Open findings" });
  await expect(summary).toContainText("High1");
  await expect(summary).toContainText("Needs review1");
  await expect(page.getByRole("note").first()).toContainText(
    "older than 72 hours",
  );
  await expect(page.getByText("1 SBOM was not checked")).toBeVisible();

  // Findings with filters.
  const table = page.getByRole("table", { name: "Findings" });
  await expect(table).toContainText("CVE-2023-5363");
  await expect(table).toContainText("DSA-5532-1");
  await expect(table).toContainText("3.0.9-1 → 3.0.11-1~deb12u2");
  await expect(table).toContainText("no fix (affected)");
  await expect(table).toContainText("Uncertain");
  await expect(table).toContainText("shop · shop-web-1");
  await page.getByLabel("Severity").selectOption("HIGH");
  await page.getByLabel("Search findings").fill("openssl");
  await page.getByLabel("Fix available").check();
  await expect
    .poll(() => queries.at(-1))
    .toMatchObject({
      state: "open",
      severity: "HIGH",
      q: "openssl",
      fixable: "true",
    });
  await expect(table.getByRole("row")).toHaveCount(2);
  await page.getByLabel("Severity").selectOption("");
  await page.getByLabel("Search findings").fill("");
  await page.getByLabel("Fix available").uncheck();

  // A finding's evidence and history, and disputing it.
  await page
    .getByRole("button", { name: /Details of TEMP-0841856-B18BAF/ })
    .click();
  let dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Provisional identifier");
  await expect(dialog).toContainText("No fixed version (affected)");
  await expect(dialog.getByLabel("Evidence")).toContainText("trivy 0.74.0");
  await expect(dialog.getByLabel("Evidence")).toContainText(
    "Debian Security Tracker",
  );
  await expect(dialog.getByLabel("History")).toContainText("detected");
  await expect(dialog.getByRole("button", { name: "Dispute" })).toBeDisabled();
  await dialog.getByLabel("Dispute note").fill("bash is not reachable");
  await dialog.getByRole("button", { name: "Dispute" }).click();
  await expect
    .poll(() => disputed)
    .toEqual({
      disputed: true,
      note: "bash is not reachable",
    });
  await dialog.getByRole("button", { name: "Close dialog" }).click();

  // SBOMs with coverage and downloads.
  await page.getByRole("tab", { name: "SBOMs (2)" }).click();
  const sboms = page.getByRole("table", { name: "SBOMs" });
  await expect(sboms).toContainText("Stale advisory data");
  await expect(sboms).toContainText("Not checked");
  await expect(sboms).toContainText("Trivy has no advisories for gentoo 2.17");
  await expect(sboms).toContainText("1 high");
  await expect(
    page.getByRole("link", {
      name: "Download the SBOM of ghcr.io/team/web:1 as SPDX",
    }),
  ).toHaveAttribute(
    "href",
    "/api/vulnerabilities/artifacts/a1/sbom?format=spdx",
  );

  // Advisory data: upload a database and save settings.
  await page.getByRole("tab", { name: "Advisory data" }).click();
  const panel = page.getByRole("region", { name: "Advisory database" });
  await expect(panel).toContainText("Trivy 0.74.0");
  await expect(panel).toContainText("Stale");
  await page.getByLabel("Database archive").setInputFiles({
    name: "db.tar.gz",
    mimeType: "application/gzip",
    buffer: Buffer.from("offline database archive"),
  });
  await expect(page.getByRole("dialog")).toContainText("Scan shop");
  assert.equal(uploaded, 24);
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close dialog" })
    .click();
  await page.getByLabel("Scan", { exact: true }).selectOption("images");
  await page.getByLabel(/Download the advisory database/).uncheck();
  await page
    .getByLabel("Database mirror")
    .fill("registry.example.org/mirror/trivy-db:2");
  await page.getByRole("button", { name: "Save settings" }).click();
  await expect(page.getByRole("status")).toContainText("Settings saved");
  assert.deepEqual(savedSettings, {
    autoScan: true,
    scope: "images",
    maxAgeHours: 72,
    autoRefresh: false,
    dbRepository: "registry.example.org/mirror/trivy-db:2",
    version: 1,
  });

  // Scanning a server.
  await page.getByRole("button", { name: "Scan a server" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel("Server", { exact: true })).toHaveValue(
    shop.id,
  );
  await dialog.getByRole("button", { name: "Scan" }).click();
  await expect
    .poll(() => scanned)
    .toEqual({
      environmentId: shop.id,
      host: false,
    });

  await page.setViewportSize({ width: 390, height: 844 });
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Close dialog" })
    .click();
  await page.getByRole("tab", { name: "Findings" }).click();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Vulnerabilities overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Vulnerability browser checks passed: missing scanner, summary, stale and unsupported notices, findings with filters, finding evidence, history and dispute, SBOM coverage and downloads, database upload, settings, scan and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
