import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import { fieldLabel, openPage } from "./support.mjs";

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
// WMI_SCREENSHOT_DIR keeps screenshots of the fixes and patch plan views.
const shot = async (name) => {
  const dir = process.env.WMI_SCREENSHOT_DIR;
  if (dir)
    await page.screenshot({
      path: `${dir}/vulnerabilities-${name}.png`,
      fullPage: true,
    });
};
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
// Vulnerabilities is in the Security & access workspace area.
const openVulnerabilities = async () => {
  await page.getByRole("button", { name: /Workspace area:/ }).click();
  await page
    .getByRole("navigation", { name: "Workspace areas" })
    .getByRole("button", { name: /^Security & Access/ })
    .click();
  await openPage(page, "Vulnerabilities");
};
try {
  await page.goto(base);
  await page.getByLabel("Setup token").fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("vuln-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-vuln-password-2026");
  await page.getByRole("button", { name: "Create workspace" }).first().click();
  await page
    .getByRole("heading", { name: "Operations Overview", exact: true })
    .waitFor();

  // Without Trivy, the page says so instead of showing zero findings.
  await openVulnerabilities();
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
    priority: 72,
    bucket: "P1",
    rationale: [
      {
        factor: "Severity",
        detail: "CVSS 7.5, severity high",
        points: 30,
        source: "trivy 0.74.0",
        asOf: null,
      },
      {
        factor: "Exploit likelihood",
        detail: "EPSS 90.0% chance of exploitation in 30 days",
        points: 18,
        source: "FIRST EPSS",
        asOf: "2026-10-09T12:00:00Z",
      },
    ],
    kev: false,
    epss: 0.9,
    workflow: "fix_pending",
    workflowNote: "",
    owner: { id: "u2", username: "ops" },
    dueAt: "2026-10-08T00:00:00Z",
    overdue: true,
    exception: null,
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
    priority: 20,
    bucket: "P4",
    rationale: [],
    epss: null,
    workflow: "new",
    owner: { id: "", username: "" },
    dueAt: null,
    overdue: false,
  };
  let policy = {
    criticality: {},
    sla: { P1: 7, P2: 30, P3: 90, P4: 180 },
    kevUrl: "https://kev.example/kev.json",
    epssUrl: "https://epss.example/epss.csv.gz",
    secondApprover: true,
    gate: {
      deployments: "warn",
      builds: "off",
      priority: "P1",
      kev: true,
      stale: "warn",
      unsupported: "warn",
      failed: "block",
    },
    windows: [
      {
        name: "Nightly",
        days: [1, 2, 3, 4, 5],
        start: "02:00",
        end: "04:00",
        timezone: "UTC",
      },
    ],
    remediation: {
      backupMaxAgeHours: 24,
      backupFirst: false,
      batchSize: 3,
      failureLimit: 1,
      healthSeconds: 60,
      requireWindow: true,
    },
    reports: { weekly: false, day: 1, hour: 8, timezone: "UTC" },
    ai: {
      enabled: true,
      model: "claude-opus-5-5",
      baseUrl: "https://api.anthropic.com",
      weekly: false,
      hasKey: true,
    },
    access: {},
    patching: {
      autoCheck: false,
      tags: "minor",
      maxPerImage: 3,
      keepPulled: false,
      recheckDays: 7,
      refresh: false,
      reboot: "window",
      osv: false,
      approval: {
        mode: "approvals",
        workspace: "",
        groups: [],
        noSelfApproval: true,
        expiresHours: 168,
      },
      auto: [],
    },
    retention: {
      resolvedDays: 365,
      scanDays: 180,
      decisionDays: 365,
      runDays: 730,
      draftDays: 365,
      backupRunDays: 0,
      reportDays: 365,
    },
    version: 1,
  };
  let reportSent = null;
  const pending = {
    id: "x1",
    kind: "accept",
    advisory: "CVE-2023-5363",
    package: "libssl3",
    scope: "all",
    scopeId: "",
    scopeName: "",
    justification: "patched build ships next week",
    requester: "ops",
    requestedAt: "2026-10-09T06:00:00Z",
    status: "pending",
    decidedBy: "",
    decidedAt: null,
    decisionNote: "",
    expiresAt: "2026-11-09T06:00:00Z",
    snapshot: { severity: "", kev: false, installed: [], fixed: [] },
    review: "",
    findings: 0,
  };
  let planned = null;
  let workflowBody = null,
    exceptionBody = null,
    decision = null,
    planBody = null,
    savedPolicy = null;
  const queries = [];
  let disputed = null;
  let fixCheck = null,
    dryRuns = 0,
    approvalAsked = 0;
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
        policy,
        intel: {
          kevVersion: "2026.10.08",
          kevReleased: "2026-10-08T20:00:00Z",
          kevFetched: "2026-10-09T01:00:00Z",
          kevCount: 1739,
          epssModel: "v2026.06.15",
          epssDate: "2026-10-09T12:00:00Z",
          epssFetched: "2026-10-09T13:00:00Z",
          epssCount: 300000,
          origin: "Downloaded",
        },
        open: { HIGH: 1, LOW: 1 },
        buckets: { P1: 1, P4: 1 },
        uncertain: 1,
        disputed: 0,
        exploited: 0,
        overdue: 1,
        accepted: 0,
        suppressed: 0,
        pendingExceptions: 1,
        coverage: [
          {
            environmentId: shop.id,
            environment: "shop",
            agent: false,
            scannedAt: "2026-10-09T06:00:00Z",
            scope: "containers",
            images: 2,
            sboms: 2,
            failed: 0,
            host: "not-agent",
            hostError: "",
            unsupported: 1,
            stale: 1,
          },
        ],
        people: [
          { id: "u1", username: "vuln-admin" },
          { id: "u2", username: "ops" },
        ],
        artifacts: [image, gentoo],
      });
    if (path === "/api/vulnerabilities/findings/f2/workflow") {
      workflowBody = JSON.parse(req.postData());
      return json(route, { ok: true });
    }
    if (path === "/api/vulnerabilities/exceptions" && req.method() === "POST") {
      exceptionBody = JSON.parse(req.postData());
      return json(route, { id: "x2" });
    }
    if (path === "/api/vulnerabilities/exceptions")
      return json(route, [pending]);
    if (path === "/api/vulnerabilities/exceptions/x1/decision") {
      decision = JSON.parse(req.postData());
      return json(route, { status: "approved" });
    }
    if (path === "/api/vulnerabilities/findings/f2/fixes")
      return json(route, {
        findingId: "f2",
        state: "no-fix",
        fixed: "",
        checkedAt: "2026-10-09T07:00:00Z",
        recheckAt: "2026-10-16T07:00:00Z",
        candidates: [],
        suggestions: [
          {
            kind: "ports",
            detail:
              "shop-web-1 publishes 443->443/tcp: stop publishing what does not need to be reachable",
          },
          {
            kind: "accept",
            detail:
              "Record what limits the risk as a mitigation, or accept the risk; WeManageIt looks for a fix again on 2026-10-16",
          },
        ],
      });
    if (path === "/api/vulnerabilities/candidates/check") {
      fixCheck = JSON.parse(req.postData());
      return json(route, { id: "j1", state: "pending" }, 202);
    }
    if (path === "/api/vulnerabilities/plans/p1/dry-run") {
      dryRuns++;
      return json(route, { id: "j1", state: "pending" }, 202);
    }
    if (path === "/api/vulnerabilities/plans/p1/approval") {
      approvalAsked++;
      return json(route, { id: "ap1", kind: "remediation" });
    }
    if (path === "/api/vulnerabilities/plans/p1")
      // The page reloads the plan after a dry run too: it is pending only
      // once approval has been asked for.
      return json(
        route,
        approvalAsked
          ? { ...planned, status: "pending", approvalId: "ap1" }
          : planned,
      );
    if (path === "/api/vulnerabilities/plans" && req.method() === "POST") {
      planBody = JSON.parse(req.postData());
      return json(
        route,
        (planned = {
          id: "p1",
          name: planBody.name,
          status: "draft",
          version: 2,
          approvalId: "",
          auto: "",
          summary: {
            clears: [
              {
                id: "f1",
                advisory: "CVE-2023-5363",
                package: "libssl3",
                target: image.name,
                bucket: "P1",
                kev: false,
                step: 0,
              },
            ],
            likely: [
              {
                id: "f9",
                advisory: "CVE-2023-5363",
                package: "libssl3",
                target: "db-01",
                bucket: "P1",
                kev: false,
                step: 1,
              },
            ],
            remains: [
              {
                id: "f2",
                advisory: temp.advisory,
                package: "bash",
                target: image.name,
                bucket: "P4",
                kev: false,
                step: 2,
                reason: "No fixed version exists",
              },
            ],
            risk: "medium",
            steps: 2,
            downtime: {
              seconds: 60,
              longest: 30,
              basis: "An estimate, not a measurement",
            },
          },
          dryRun: {
            at: "2026-10-10T06:05:00Z",
            ok: true,
            steps: [
              {
                index: 0,
                action: "update-image",
                target: image.name,
                environment: "shop",
                ok: true,
                checks: [
                  {
                    name: "Registry",
                    ok: true,
                    detail:
                      "ghcr.io/team/web:1.2.4 is still the checked image 333333333333",
                  },
                ],
                changes: [
                  "shop line 3: - image: ghcr.io/team/web:1",
                  "shop line 3: + image: ghcr.io/team/web:1.2.4",
                ],
                restarts: [],
                reboot: false,
              },
            ],
          },
          filter: planBody.filter,
          createdBy: "vuln-admin",
          createdAt: "2026-10-10T06:00:00Z",
          reviewedBy: "",
          reviewedAt: null,
          reviewNote: "",
          items: [
            {
              action: "update-image",
              artifactId: "a1",
              kind: "image",
              target: image.name,
              risk: "low",
              detail:
                "Update to ghcr.io/team/web:1.2.4 (a patch release): it was pulled and scanned, and no longer has these 1 findings",
              changes: [
                {
                  kind: "stack",
                  environmentId: shop.id,
                  target: "shop",
                  detail:
                    "Change the stack shop's Compose file (web → ghcr.io/team/web:1.2.4), then redeploy those services",
                },
              ],
              findings: [
                {
                  id: "f1",
                  advisory: "CVE-2023-5363",
                  package: "libssl3",
                  installed: "3.0.9-1",
                  fixed: "3.0.11-1~deb12u2",
                  status: "fixed",
                  bucket: "P1",
                  kev: false,
                },
              ],
            },
            {
              action: "upgrade-packages",
              artifactId: "h1",
              kind: "host",
              target: "db-01",
              detail:
                "Upgrade 1 packages on db-01 to their fixed versions: libssl3 3.0.9-1 → 3.0.11-1~deb12u2",
              command:
                "apt-get update && apt-get install --only-upgrade libssl3",
              findings: [
                {
                  id: "f9",
                  advisory: "CVE-2023-5363",
                  package: "libssl3",
                  installed: "3.0.9-1",
                  fixed: "3.0.11-1~deb12u2",
                  status: "fixed",
                  bucket: "P1",
                  kev: false,
                },
              ],
            },
            {
              action: "no-fix",
              artifactId: "a1",
              kind: "image",
              target: image.name,
              detail: "No fixed version exists (affected).",
              findings: [
                {
                  id: "f2",
                  advisory: temp.advisory,
                  package: "bash",
                  installed: "5.2",
                  fixed: "",
                  status: "affected",
                  bucket: "P4",
                  kev: false,
                },
              ],
            },
          ],
        }),
      );
    }
    if (path === "/api/vulnerabilities/plans") return json(route, []);
    if (path === "/api/vulnerabilities/runs") return json(route, []);
    if (path === "/api/vulnerabilities/reports") return json(route, []);
    if (path === "/api/vulnerabilities/drafts") return json(route, []);
    if (path === "/api/vulnerabilities/reports/summary/send") {
      reportSent = true;
      return json(route, { sent: "Weekly summary" });
    }
    if (path === "/api/vulnerabilities/gate")
      return json(route, [
        {
          id: "g1",
          at: "2026-10-09T07:00:00Z",
          kind: "deployment",
          environment: "shop",
          subject: "stack shop",
          jobId: "",
          outcome: "blocked",
          reasons: ["block: ghcr.io/team/web:1: CVE-2023-5363 in libssl3 (P1)"],
          exceptions: [],
        },
      ]);
    if (path === "/api/vulnerabilities/policy") {
      savedPolicy = JSON.parse(req.postData());
      policy = { ...savedPolicy, version: 3 };
      return json(route, policy);
    }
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
  await openVulnerabilities();

  // Summary, stale data and unsupported SBOMs stand out.
  const summary = page.getByRole("region", { name: "Open findings" });
  await expect(summary).toContainText("P11open");
  await expect(summary).toContainText("Overdue1");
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
  await expect(table).toContainText("EPSS 90%");
  await expect(table).toContainText("Overdue");
  await expect(table).toContainText("ops · due");
  await page.getByLabel("Severity").selectOption("HIGH");
  await page.getByLabel("Search findings").fill("openssl");
  await page.getByLabel("Fix available").check();
  await page.getByLabel(fieldLabel("Priority")).selectOption("P1");
  await page.getByLabel(fieldLabel("Owner")).selectOption("u2");
  await page.getByLabel("Fix state").selectOption("no-fix");
  await expect
    .poll(() => queries.at(-1))
    .toMatchObject({
      fix: "no-fix",
      state: "open",
      severity: "HIGH",
      q: "openssl",
      fixable: "true",
      priority: "P1",
      owner: "u2",
    });
  await page.getByLabel(fieldLabel("Priority")).selectOption("");
  await page.getByLabel(fieldLabel("Owner")).selectOption("");
  await page.getByLabel("Fix state").selectOption("");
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
  // Nothing fixes it: said so, with what limits the risk and a recheck.
  const fixes = dialog.getByRole("region", { name: "Fixes" });
  await expect(fixes).toContainText("No fix exists");
  await expect(fixes).toContainText("shop-web-1 publishes 443->443/tcp");
  await expect(fixes).toContainText("Looked at again on");
  await shot("finding-fixes");
  await expect(dialog.getByRole("button", { name: "Dispute" })).toBeDisabled();
  await dialog.getByLabel("Dispute note").fill("bash is not reachable");
  await dialog.getByRole("button", { name: "Dispute" }).click();
  await expect
    .poll(() => disputed)
    .toEqual({
      disputed: true,
      note: "bash is not reachable",
    });
  // The dispute reloads the finding; wait before editing its workflow.
  await expect(dialog.getByLabel("Dispute note")).toHaveValue("");
  await dialog.getByLabel("State").selectOption("investigating");
  await dialog.getByLabel("Owner").selectOption("u2");
  await dialog
    .getByLabel(fieldLabel("Note"))
    .fill("checking whether bash is reachable");
  await dialog.getByRole("button", { name: "Save workflow" }).click();
  await expect
    .poll(() => workflowBody)
    .toEqual({
      state: "investigating",
      ownerId: "u2",
      note: "checking whether bash is reachable",
    });
  await dialog.getByRole("button", { name: "Ask for an exception" }).click();
  const request = dialog.getByRole("form", { name: "Exception request" });
  await expect(request.getByLabel("Advisory")).toHaveValue(
    "TEMP-0841856-B18BAF",
  );
  await request.getByLabel("Exception").selectOption("mitigate");
  await request.getByLabel("Residual risk").selectOption("low");
  await request
    .getByLabel("Justification")
    .fill("bash only runs our entrypoint");
  await request.getByRole("button", { name: "Ask for approval" }).click();
  await expect
    .poll(() => exceptionBody)
    .toMatchObject({
      kind: "mitigate",
      advisory: "TEMP-0841856-B18BAF",
      package: "bash",
      scope: "artifact",
      scopeId: "a1",
      justification: "bash only runs our entrypoint",
      mitigation: "restrict-network",
      residualRisk: "low",
    });
  await fixes.getByRole("button", { name: "Check for fixes" }).click();
  await expect.poll(() => fixCheck).toEqual({ findingId: "f2" });
  const job = page.getByRole("dialog").filter({ hasText: "Scanning shop." });
  await job.getByRole("button", { name: "Close dialog" }).click();
  await dialog.getByRole("button", { name: "Close dialog" }).click();

  // Exceptions: approve the pending request.
  await page.getByRole("tab", { name: "Exceptions (1 pending)" }).click();
  const exceptions = page.getByRole("table", { name: "Exceptions" });
  await expect(exceptions).toContainText("patched build ships next week");
  await page
    .getByRole("button", { name: "Approve Risk acceptance CVE-2023-5363" })
    .click();
  await page.getByRole("dialog").getByLabel("Note").fill("ok for a month");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "Approve" })
    .click();
  await expect
    .poll(() => decision)
    .toEqual({ approve: true, note: "ok for a month" });

  // Remediation plan.
  await page.getByRole("tab", { name: "Remediation" }).click();
  await page.getByLabel("Plan name").fill("October");
  await page.getByRole("button", { name: "Generate plan" }).click();
  await expect
    .poll(() => planBody)
    .toEqual({
      name: "October",
      filter: { environment: "", priority: ["P1", "P2"] },
    });
  const plan = page.getByRole("dialog");
  const what = plan.getByLabel("What the plan does");
  await expect(what).toContainText("Clears1");
  await expect(what).toContainText("Probably clears1");
  await expect(what).toContainText("Remain1");
  await expect(what).toContainText("Riskmedium");
  await plan.getByText("1 findings remain, and why").click();
  await expect(plan).toContainText("No fixed version exists");
  const steps = plan.getByLabel("Plan steps");
  await expect(steps).toContainText("Update the image");
  await expect(steps.getByLabel("Changes")).toContainText("Compose file");
  await expect(steps).toContainText("Upgrade packages");
  await expect(steps).toContainText(
    "apt-get update && apt-get install --only-upgrade libssl3",
  );
  await expect(steps).toContainText("No fix available");
  // A draft plan cannot run until it is reviewed.
  await expect(plan.getByLabel("Runs")).toContainText(
    "Plans run once an administrator has reviewed them",
  );
  await expect(plan).toContainText("Dry run passed");
  await plan.getByText("Dry run passed").click();
  await expect(plan).toContainText("+ image: ghcr.io/team/web:1.2.4");
  await shot("plan");
  // Approved in Approvals, so there is no review form.
  await expect(plan.getByRole("button", { name: "Mark reviewed" })).toHaveCount(
    0,
  );
  await plan.getByRole("button", { name: "Request approval" }).click();
  await expect.poll(() => approvalAsked).toBe(1);
  await expect(plan).toContainText("Waiting for an administrator in Approvals");
  await plan.getByRole("button", { name: "Dry run" }).click();
  await expect.poll(() => dryRuns).toBe(1);
  await page
    .getByRole("dialog")
    .filter({ hasText: "Scanning shop." })
    .getByRole("button", { name: "Close dialog" })
    .click();
  await plan.getByRole("button", { name: "Close dialog" }).click();

  // Coverage and gate decisions.
  await page.getByRole("tab", { name: "Coverage" }).click();
  const covered = page.getByRole("table", { name: "Coverage" });
  await expect(covered).toContainText("2 of 2 with SBOMs");
  await expect(covered).toContainText("No agent");
  await expect(covered).toContainText("1 unsupported");
  // Reports: downloads, Alerters and AI drafts.
  await page.getByRole("tab", { name: "Reports" }).click();
  await expect(
    page.getByRole("link", { name: "Download Summary as md" }),
  ).toHaveAttribute("href", "/api/vulnerabilities/reports/summary?format=md");
  await expect(
    page.getByRole("link", { name: "Download Backup coverage as csv" }),
  ).toHaveAttribute("href", "/api/vulnerabilities/reports/backups?format=csv");
  await page
    .getByRole("button", { name: "Send Summary to the Alerters" })
    .click();
  await expect(page.getByRole("status")).toContainText("Sent Weekly summary");
  assert.ok(reportSent);
  await expect(
    page.getByRole("button", { name: "Draft this week's report" }),
  ).toBeEnabled();
  await page.getByRole("tab", { name: "Gate" }).click();
  await expect(
    page.getByRole("table", { name: "Gate decisions" }),
  ).toContainText("CVE-2023-5363 in libssl3 (P1)");

  // Policy.
  await page.getByRole("tab", { name: "Policy" }).click();
  await expect(
    page.getByRole("region", { name: "Exploitation data" }),
  ).toContainText("CISA KEV 2026.10.08, 1739 vulnerabilities");
  await page.getByLabel("Criticality of shop").selectOption("critical");
  await page.getByLabel("Deployments").selectOption("block");
  await expect(page.getByLabel("Window name")).toHaveValue("Nightly");
  await page.getByLabel("Batch size").fill("2");
  await page.getByLabel(/Check for fixes after each scan/).check();
  await page.getByLabel(fieldLabel("Tags")).selectOption("patch");
  await page.getByRole("button", { name: "Add a rule" }).first().click();
  await page.getByLabel("Rule name").fill("Rebuilt tags at night");
  await shot("policy");
  await page.getByRole("button", { name: "Save policy" }).click();
  await expect.poll(() => savedPolicy?.gate.deployments).toBe("block");
  assert.deepEqual(savedPolicy.criticality, { [shop.id]: "critical" });
  assert.equal(savedPolicy.version, 1);
  assert.equal(savedPolicy.remediation.batchSize, 2);
  assert.equal(savedPolicy.windows[0].start, "02:00");
  assert.equal(savedPolicy.patching.autoCheck, true);
  assert.equal(savedPolicy.patching.tags, "patch");
  assert.deepEqual(savedPolicy.patching.auto, [
    {
      name: "Rebuilt tags at night",
      sources: ["image-digest"],
      priorities: [],
      maxRisk: "low",
      reboot: false,
    },
  ]);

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
  await page.getByLabel(fieldLabel("Scan")).selectOption("images");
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
  await page.getByRole("button", { name: "Scan a Server" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel(fieldLabel("Server"))).toHaveValue(shop.id);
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
  await page
    .getByRole("button", { name: /Details of TEMP-0841856-B18BAF/ })
    .click();
  await page.getByRole("region", { name: "Fixes" }).waitFor();
  await shot("finding-fixes-mobile");
  await page.getByRole("button", { name: "Close dialog" }).click();
  assert.deepEqual(errors, []);
  console.log(
    "Vulnerability browser checks passed: missing scanner, priority summary, stale and unsupported notices, findings with priority, owner and filters, evidence, history, dispute, workflow and mitigation request, fixes with suggestions and a fix check, the fix-state filter, exception approval, remediation plan with its summary, changes, dry run and approval request, coverage, reports (downloads, Alerters, AI drafts), gate decisions, policy with windows, remediation limits and patching rules, SBOMs and downloads, database upload, settings, scan and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
