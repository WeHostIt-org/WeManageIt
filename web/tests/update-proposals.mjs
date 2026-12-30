// Update Proposals in a real browser against the built app (npm run build),
// with Core's API mocked: reviewing and merging a proposal, an unscanned
// image never called clean, adding a source with nothing automatic, an
// operator who can read but not change, and no sideways scroll at 320 px.
//
//   node tests/update-proposals.mjs [dist]
//
// WMI_TEST_SHOTS, when set, is a folder for screenshots.
import { chromium } from "@playwright/test";
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const web = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.resolve(process.argv[2] || path.join(web, "dist"));
if (!fs.existsSync(path.join(dist, "index.html")))
  throw new Error("Build the app first (npm run build), or pass its folder");
const shots = process.env.WMI_TEST_SHOTS;
if (shots) fs.mkdirSync(shots, { recursive: true });
const types = {
  ".js": "text/javascript",
  ".css": "text/css",
  ".html": "text/html",
  ".svg": "image/svg+xml",
  ".json": "application/json",
  ".woff2": "font/woff2",
  ".png": "image/png",
};
const ago = (hours) => new Date(Date.now() - hours * 3_600_000).toISOString();
const digest = (c) => "sha256:" + c.repeat(64);
const anyTime = { days: [], start: "00:00", end: "00:00", timezone: "UTC" };
const policy = {
  reach: "minor",
  pin: "keep",
  grouping: "image",
  separateMajor: true,
  proposeWindow: anyTime,
  maxOpen: 5,
  maxPerDay: 5,
  branchPrefix: "wmi/updates/",
  title: "Update {summary}",
  message: "{title}",
  labels: ["updates"],
  reviewers: [],
  ownerReviewers: [],
  autoRebase: true,
  auto: false,
  autoReach: "patch",
  applyWindow: anyTime,
  autoWithoutChecks: false,
  requireBackup: false,
  watchMinutes: 15,
  revertOnFailure: true,
};
const source = (id, name, kind, targetName, over = {}) => ({
  id,
  name,
  kind,
  targetId: "t-" + id,
  targetName,
  environmentId: "",
  branch: "",
  include: [],
  exclude: [],
  enabled: true,
  intervalMinutes: 1440,
  policy,
  version: 1,
  owner: "ada",
  nextScan: ago(-9),
  lastScan: ago(3),
  error: "",
  waiting: 0,
  ...over,
});
const sources = [
  source("s1", "Infrastructure", "repository", "team/infra", {
    branch: "main",
    waiting: 2,
  }),
  source("s2", "Shop", "stack", "shop", {
    policy: {
      ...policy,
      auto: true,
      applyWindow: { ...anyTime, days: [6, 0], start: "02:00", end: "04:00" },
    },
  }),
  source("s3", "Edge Containers", "server", "edge-1", {
    error: "The Server did not answer.",
  }),
];
const none = { critical: 0, high: 0, medium: 0, low: 0 };
const proposal = (id, title, s, updates, over = {}, evidence = {}) => ({
  id,
  sourceId: s.id,
  source: s.name,
  kind: s.kind,
  title,
  state: "open",
  change: updates[0].change,
  updates,
  evidence: {
    findings: updates.slice(0, 1).map((u) => ({
      from: u.from,
      to: u.to,
      before: { ...none, critical: 2, high: 5, medium: 11 },
      after: { ...none, medium: 3 },
      source: "https://git.example.com/team/web",
      policy: "",
      notes: {
        version: "v1.4.0",
        url: "https://github.com/team/web/releases/tag/v1",
        text: "## Faster checkout\n<img src=x>",
        cut: true,
      },
    })),
    affected: [
      {
        kind: "stack",
        id: "st1",
        name: "shop",
        environmentId: "e1",
        alerts: 0,
        owner: "Shop Team",
        rules: [{ mode: "warn", message: "Baseline: web has no memory limit" }],
        readiness: [{ service: "Checkout", level: "Silver", score: 71 }],
      },
    ],
    monitors: [{ kind: "monitor", id: "m1", name: "Shop Checkout" }],
    downtimeSeconds: 24,
    rollback:
      "Revert the merge commit in the Git provider, or use Propose Revert in WeManageIt.",
    ...evidence,
  },
  revert: false,
  branch: s.kind === "repository" ? "wmi/updates/web-3f9a1c" : "",
  commit: "a".repeat(40),
  number: s.kind === "repository" ? 41 : 0,
  url:
    s.kind === "repository"
      ? "https://git.example.com/team/infra/-/merge_requests/41"
      : "",
  checks: s.kind === "repository" ? "passed" : "",
  edited: false,
  tampered: "",
  conflict: false,
  message: "",
  jobId: "",
  actor: "",
  automatic: false,
  since: ago(60),
  createdAt: ago(50),
  updatedAt: ago(2),
  appliedAt: null,
  ...over,
});
const update = (image, from, to, change, file, where, line) => ({
  path: file,
  where,
  kind: "compose",
  from: `${image}:${from}`,
  to: `${image}:${to}`,
  change,
  line,
  digest: digest("2"),
});
const web1 = update(
  "registry.example.com/team/web",
  "1.2.0@" + digest("1"),
  "1.4.0@" + digest("2"),
  "minor",
  "shop/compose.yaml",
  "web",
  4,
);
const open = [
  proposal("p1", "Update web to 1.4.0", sources[0], [
    web1,
    { ...web1, where: "worker", line: 9 },
  ]),
  proposal(
    "p2",
    "Update postgres to 17.2",
    sources[0],
    [
      update(
        "postgres",
        "16.4-alpine",
        "17.2-alpine",
        "major",
        "shop/compose.yaml",
        "db",
        14,
      ),
    ],
    { number: 42, checks: "failed", updatedAt: ago(5) },
    {
      findings: [
        {
          from: "postgres:16.4-alpine",
          to: "postgres:17.2-alpine",
          before: { ...none, high: 1 },
          after: null,
          source: "",
          policy: "",
        },
      ],
    },
  ),
  proposal(
    "p3",
    "Update redis to 7.4.1",
    sources[1],
    [update("redis", "7.4.0", "7.4.1", "patch", "compose.yaml", "cache", 21)],
    { message: "Waits for its window.", updatedAt: ago(8) },
  ),
];
const past = [
  proposal("p4", "Update web to 1.2.0", sources[1], [web1], {
    state: "applied",
    appliedAt: ago(70),
    actor: "ada",
    jobId: "j1",
    message: "Applied, and healthy after it.",
  }),
  proposal("p5", "Update proxy to 3.2.0", sources[0], [web1], {
    state: "failed",
    appliedAt: ago(90),
    message:
      "After the merge these are not healthy: edge/proxy. A revert waits for review.",
  }),
];
const image = (reference, state, over = {}) => ({
  sourceId: "s1",
  source: "Infrastructure",
  path: "shop/compose.yaml",
  where: "web",
  kind: "compose",
  line: 4,
  reference,
  state,
  change: "",
  target: "",
  message: "",
  scanned: true,
  vulnerabilities: none,
  proposalId: "",
  since: null,
  checkedAt: ago(3),
  ...over,
});
const images = [
  image(web1.from, "outdated", {
    change: "minor",
    target: web1.to,
    since: ago(60),
    vulnerabilities: { ...none, critical: 2, high: 5 },
  }),
  image("postgres:16.4-alpine", "outdated", {
    where: "db",
    line: 14,
    change: "major",
    target: "postgres:17.2-alpine",
    since: ago(24 * 45),
    vulnerabilities: { ...none, high: 1 },
  }),
  image("redis:7.4.1", "current", { where: "cache", line: 21 }),
  image("nginx:latest", "skipped", {
    where: "proxy",
    line: 30,
    scanned: false,
    message:
      "Its tag latest moves by itself. Pin a version, or add a rule that pins its digest.",
  }),
];
const settings = {
  enabled: true,
  publicHosts: ["docker.io", "ghcr.io", "quay.io"],
  refreshMinutes: 5,
  notify: true,
  version: 1,
};
const answers = {
  "/update-bot": {
    settings,
    kinds: ["repository", "stack", "server"],
    sources: 3,
    images: 38,
    outdated: {
      total: 9,
      digest: 1,
      patch: 4,
      minor: 3,
      major: 1,
      week: 5,
      month: 2,
      older: 2,
      severe: 3,
    },
    skipped: 4,
    ignored: 1,
    open: 3,
    waiting: 2,
    failed: 1,
    hoursToUpdate: 62,
    applied: 14,
  },
  "/update-bot/sources": sources,
  "/update-bot/images": images,
  "/update-bot/rules": [
    {
      id: "r1",
      sourceId: "",
      image: "postgres",
      reach: "minor",
      pin: "",
      allow: "",
      group: "",
      enabled: true,
    },
    {
      id: "r2",
      sourceId: "s1",
      image: "registry.example.com/team/*",
      reach: "",
      pin: "digest",
      allow: "",
      group: "Shop",
      enabled: true,
    },
  ],
  "/update-bot/ignores": [
    {
      id: "i1",
      image: "mariadb",
      tag: "",
      reason: "The vendor supports 10.11 only",
      expiresAt: ago(-24 * 60),
      createdAt: ago(240),
      createdBy: "ada",
      expired: false,
    },
  ],
  "/update-bot/events": [
    {
      at: ago(2),
      sourceId: "s1",
      source: "Infrastructure",
      proposalId: "p1",
      outcome: "updated",
      message: "Updated Update web to 1.4.0",
    },
    {
      at: ago(70),
      sourceId: "s2",
      source: "Shop",
      proposalId: "p4",
      outcome: "applied",
      message: "Update web to 1.2.0: Applied, and healthy after it.",
    },
  ],
  "/git/repositories": [{ id: "g1", name: "team/infra" }],
  "/environments": [
    {
      id: "e1",
      name: "edge-1",
      kind: "docker",
      endpoint: "agent://e1",
      tags: [],
      status: "online",
    },
  ],
  "/stacks": [],
  "/auth/status": { setupRequired: false },
  "/settings": { instanceName: "Example", refreshSeconds: 600 },
  "/me/sections": { hidden: [], sidebarCollapsed: false, locks: {} },
};

const browser = await chromium.launch({
  headless: true,
  ...(process.env.WMI_BROWSER_EXECUTABLE
    ? { executablePath: process.env.WMI_BROWSER_EXECUTABLE }
    : { channel: "msedge" }),
});
const errors = [];
async function start(width, height, role = "admin", colorScheme = "dark") {
  const context = await browser.newContext({
    viewport: { width, height },
    reducedMotion: "reduce",
    colorScheme,
  });
  const sent = [];
  await context.route("http://wmi.test/**", async (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (!url.pathname.startsWith("/api/")) {
      const file = path.join(
        dist,
        url.pathname === "/" ? "index.html" : url.pathname,
      );
      if (!fs.existsSync(file)) return route.fulfill({ status: 404 });
      return route.fulfill({
        body: fs.readFileSync(file),
        contentType: types[path.extname(file)] || "application/octet-stream",
      });
    }
    const p = url.pathname.slice(4);
    if (p === "/me")
      return route.fulfill({
        json: { id: "u1", username: "ada", role, displayName: "Ada" },
      });
    if (p.startsWith("/update-bot") && request.method() !== "GET") {
      sent.push([request.method(), p, request.postDataJSON()]);
      return route.fulfill({
        json:
          p === "/update-bot/sources"
            ? sources[0]
            : p.endsWith("/scan")
              ? { id: "", kind: "updatebot.scan" }
              : open[0],
      });
    }
    if (p === "/update-bot/proposals")
      return route.fulfill({
        json: url.searchParams.get("state") === "past" ? past : open,
      });
    if (p === "/events") return route.abort();
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("http://wmi.test/#Update%20proposals");
  await page
    .locator("h1:visible", { hasText: "Update Proposals" })
    .first()
    .waitFor();
  await page
    .getByRole("table", { name: "Proposals" })
    .getByText("Update web to 1.4.0")
    .waitFor();
  return { page, sent, context };
}
const shoot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({ path: path.join(shots, name + ".png") });
};
const over = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);

try {
  const { page, sent, context } = await start(1440, 1000);
  await shoot(page, "proposals-dark");
  const row = (name) =>
    page
      .getByRole("table", { name: "Proposals" })
      .getByRole("row")
      .filter({ hasText: name });
  // Failed checks stop a merge, and an unscanned image says so.
  assert.ok(
    await row("postgres")
      .getByRole("button", { name: "Merge Update postgres to 17.2" })
      .isDisabled(),
  );
  await row("postgres").getByText("Not scanned").waitFor();
  await row("postgres").getByText("Checks failed").waitFor();

  // Review, then merge after a question that names what restarts.
  await row("web to 1.4.0")
    .getByRole("button", { name: "Review Update web to 1.4.0" })
    .click();
  const review = page.getByRole("dialog", { name: "Update web to 1.4.0" });
  await review.getByText("Shop Checkout").waitFor();
  // Who owns it, what the deploy policies find, and the release notes as
  // they were written.
  await review.getByText("Owned by Shop Team").waitFor();
  await review.getByText("Readiness of Checkout: Silver (71%)").waitFor();
  await review.getByText("shop: Baseline: web has no memory limit").waitFor();
  await review.locator("summary").click();
  await review.getByText("<img src=x>").waitFor();
  await shoot(page, "review-dark");
  await review.getByRole("button", { name: "Merge", exact: true }).click();
  const ask = page.getByRole("alertdialog");
  await ask.getByText("This restarts shop.").waitFor();
  await shoot(page, "merge-question");
  await ask.getByRole("button", { name: "Merge Request" }).click();
  await page.getByText("Merged. Its Stacks are watched").waitFor();
  assert.deepEqual(sent.pop().slice(0, 2), [
    "POST",
    "/update-bot/proposals/p1/apply",
  ]);
  await page.keyboard.press("Escape");
  await review.waitFor({ state: "hidden" });

  await page.getByLabel("Show proposals").selectOption("past");
  await page
    .getByText("Rolled Back")
    .or(page.getByText("Failed"))
    .first()
    .waitFor();
  await shoot(page, "past");

  for (const [tab, text] of [
    ["Images", "postgres"],
    ["Sources", "Edge Containers"],
    ["Rules", "mariadb"],
    ["Activity", "healthy after it"],
    ["Settings", "Public Registries"],
  ]) {
    await page.getByRole("tab", { name: tab, exact: true }).click();
    await page.getByRole("tabpanel").getByText(text).first().waitFor();
    assert.ok((await over(page)) <= 0, tab + " scrolls sideways");
    await shoot(page, tab.toLowerCase());
  }

  // A new source applies nothing by itself unless someone says so.
  await page
    .getByRole("button", { name: "Add Source", exact: true })
    .first()
    .click();
  const form = page.getByRole("dialog", { name: "Add Update Source" });
  const auto = form.getByLabel("Apply updates automatically");
  assert.equal(await auto.isChecked(), false);
  await form.getByLabel("Git Repository").selectOption("g1");
  await shoot(page, "add-source");
  await auto.check();
  await form.getByText("Requests merge without a person").waitFor();
  await auto.scrollIntoViewIfNeeded();
  await shoot(page, "add-source-automatic");
  await auto.uncheck();
  await form.getByRole("button", { name: "Add Source" }).click();
  await form.waitFor({ state: "hidden" });
  const added = sent.find((s) => s[1] === "/update-bot/sources");
  assert.equal(added[2].policy.auto, false);
  assert.equal(added[2].targetId, "g1");
  assert.equal(added[2].name, "team/infra");
  await context.close();

  // An operator reads, and is offered nothing that changes anything.
  const operator = await start(1440, 900, "operator", "light");
  await shoot(operator.page, "operator-light");
  for (const name of ["Add Source", /^Merge /, /^Apply /])
    assert.equal(await operator.page.getByRole("button", { name }).count(), 0);
  assert.equal(
    await operator.page.getByRole("tab", { name: "Settings" }).count(),
    0,
  );
  await operator.context.close();

  const phone = await start(320, 700);
  // Tables become cards once they are measured.
  await phone.page.locator("table[data-cards]").waitFor();
  await shoot(phone.page, "phone");
  await phone.page
    .locator("table[data-cards] tbody tr")
    .first()
    .scrollIntoViewIfNeeded();
  await shoot(phone.page, "phone-card");
  const wide = await phone.page.evaluate(() =>
    [...document.querySelectorAll("#main-content *")]
      .filter((e) => e.getBoundingClientRect().right > window.innerWidth + 1)
      .filter((e) => !e.closest("[role=tablist]"))
      .filter((e) => {
        // Inside a scrolling box, only what is positioned outside it counts.
        const box = e.closest(".table-wrap");
        return !box || (e.offsetParent && !box.contains(e.offsetParent));
      })
      .slice(0, 8)
      .map((e) => `${e.tagName}.${e.className}: ${e.textContent.trim()}`),
  );
  assert.ok(
    (await over(phone.page)) <= 0,
    "scrolls sideways at 320 px: " + wide.join(", "),
  );
  await phone.context.close();
  assert.deepEqual(errors, []);
  console.log("ok  update proposals");
} finally {
  await browser.close();
}
