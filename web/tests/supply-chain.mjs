// Supply Chain in a real browser against the built app (npm run build), with
// Core's API mocked: an unchecked image never called unsigned, searching by
// package URL, trusting a signer and adding a rule that warns by default,
// what starts outside a deployment, a licence exception, a VEX statement, a viewer who can only read, and no
// sideways scroll at 320 px.
//
//   node tests/supply-chain.mjs [dist]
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

const signer = {
  kind: "identity",
  root: "r2",
  name: "Pipelines",
  subject: "https://git.example.com/team/web//.ci.yml@refs/heads/main",
  issuer: "https://git.example.com",
  repository: "https://git.example.com/team/web",
  signedAt: ago(30),
};
const check = (repository, d, state, over = {}) => ({
  repository,
  digest: d,
  state,
  signers: [],
  attestations: [],
  problems: [],
  checkedAt: ago(2),
  ...over,
});
const base = {
  name: "",
  outdated: false,
  error: "",
  system: "",
  ends: "",
  retired: false,
  proposalId: "",
  proposal: "",
};
const image = (reference, d, over = {}) => ({
  reference,
  digest: d,
  servers: ["edge-1"],
  uses: ["shop"],
  check: null,
  sbomId: "a1",
  documents: [],
  base,
  ...over,
});
const document = {
  id: "d1",
  sbomId: "a9",
  repository: "registry.example.com/team/web",
  digest: digest("a"),
  stackId: "st1",
  stack: "shop",
  format: "cyclonedx",
  components: 412,
  createdAt: ago(31),
  createdBy: "pipeline",
};
const images = [
  image("registry.example.com/team/web:1.4.0", digest("a"), {
    servers: ["edge-1", "edge-2"],
    uses: ["shop", "status"],
    check: check("registry.example.com/team/web", digest("a"), "verified", {
      signers: [signer],
      attestations: [
        {
          type: "https://slsa.dev/provenance/v1",
          signer,
          repository: "https://git.example.com/team/web",
          commit: "c".repeat(40),
        },
      ],
    }),
    documents: [document],
    base: {
      ...base,
      name: "docker.io/library/debian:12",
      outdated: true,
      system: "debian 12.5",
      ends: "2028-06-30",
      proposalId: "p1",
      proposal: "Update debian to its newest build",
    },
  }),
  image("postgres:16.4", digest("b"), {
    check: check("docker.io/library/postgres", digest("b"), "unsigned"),
    base: { ...base, system: "debian 12.5", ends: "2028-06-30" },
  }),
  image("registry.example.com/vendor/agent:2", digest("c"), {
    check: check(
      "registry.example.com/vendor/agent",
      digest("c"),
      "unverified",
      { problems: ["No trusted key made this signature."] },
    ),
    sbomId: "",
    base: {
      ...base,
      system: "alpine 3.18.4",
      ends: "2025-05-09",
      retired: true,
    },
  }),
  image("local-build:dev", "", { uses: ["scratch"] }),
];
const settings = {
  publicHosts: ["docker.io", "ghcr.io"],
  recheckHours: 24,
  allowLicences: [],
  denyLicences: ["AGPL-*"],
  releases: [
    { system: "alpine 3.18", ends: "2025-05-09" },
    { system: "debian 12", ends: "2028-06-30" },
  ],
  otherImages: "allow",
  starts: "warn",
  sbomLimitMib: 16,
  sbomPerHour: 120,
  version: 3,
};
const roots = [
  {
    id: "r1",
    kind: "key",
    name: "Release Key",
    content: "-----BEGIN PUBLIC KEY-----\n",
    logs: "",
    fingerprint: "3f9a1c".repeat(10),
    version: 1,
    createdAt: ago(900),
    createdBy: "ada",
  },
  {
    id: "r2",
    kind: "authority",
    name: "Pipelines",
    content: "-----BEGIN CERTIFICATE-----\n",
    logs: "-----BEGIN PUBLIC KEY-----\n",
    fingerprint: "77ab02".repeat(10),
    version: 1,
    createdAt: ago(800),
    createdBy: "ada",
  },
];
const component = (name, version, purl, licenses, uses) => ({
  name,
  version,
  ecosystem: purl.slice(4).split("/")[0],
  purl,
  licenses,
  servers: 1,
  stacks: 1,
  uses,
});
const components = {
  total: 2,
  items: [
    component(
      "lodash",
      "4.17.21",
      "pkg:npm/lodash@4.17.21",
      ["MIT"],
      [
        {
          serverId: "e1",
          serverName: "edge-1",
          kind: "container",
          resource: "shop-web-1",
          stackId: "st1",
          stack: "shop",
        },
        {
          serverId: "",
          serverName: "",
          kind: "document",
          resource: "registry.example.com/team/worker@" + digest("e"),
        },
      ],
    ),
    component(
      "openssl",
      "3.0.11-1~deb12u2",
      "pkg:deb/debian/openssl@3.0.11-1~deb12u2",
      ["Apache-2.0"],
      [
        {
          serverId: "e1",
          serverName: "edge-1",
          kind: "container",
          resource: "shop-db-1",
        },
      ],
    ),
  ],
};
const answers = {
  "/supply-chain": {
    settings,
    images: 4,
    verified: 1,
    unverified: 1,
    unsigned: 1,
    withSbom: 3,
    bases: 2,
    denied: 1,
    unlisted: 0,
    roots: 2,
    rules: 1,
    statements: 2,
  },
  "/supply-chain/images": images,
  "/supply-chain/starts": {
    mode: "warn",
    servers: [
      {
        environmentId: "e1",
        name: "web-01",
        watching: true,
        sentAt: "2026-12-20T10:00:00Z",
        error: "",
        images: [
          {
            imageId: "sha256:" + "d".repeat(64),
            references: ["docker.io/library/redis:7"],
            outcome: "denied",
            reasons: ["No trusted signature."],
          },
        ],
        allowed: [
          {
            environmentId: "e1",
            imageId: "sha256:" + "e".repeat(64),
            reference: "docker.io/library/nginx:1.27",
            reason: "Moves to the registry in January",
            createdAt: "2026-12-19T10:00:00Z",
            createdBy: "ada",
          },
        ],
      },
      {
        environmentId: "e2",
        name: "web-02",
        watching: false,
        sentAt: null,
        error: "The agent is too old.",
        images: [],
        allowed: [],
      },
    ],
  },
  "/supply-chain/components": components,
  "/supply-chain/roots": roots,
  "/supply-chain/rules": [
    {
      id: "u1",
      name: "Our Own Images",
      enabled: true,
      mode: "block",
      images: ["registry.example.com/team/*"],
      environmentIds: [],
      signers: [
        {
          root: "r2",
          subject: "https://git.example.com/team/*",
          issuer: "https://git.example.com",
        },
      ],
      repositories: ["https://git.example.com/team/*"],
    },
    {
      id: "u2",
      name: "Base Images",
      enabled: true,
      mode: "block",
      needsSigners: true,
      images: ["registry.example.com/base/*"],
      environmentIds: [],
      signers: [],
      repositories: [],
    },
  ],
  "/supply-chain/decisions": [
    {
      id: "x1",
      at: ago(5),
      environment: "edge-1",
      subject: "stack shop",
      outcome: "passed",
      reasons: [],
    },
    {
      id: "x2",
      at: ago(28),
      environment: "edge-2",
      subject: "container worker",
      outcome: "blocked",
      reasons: [
        "registry.example.com/team/worker:2: it is not signed (rule Our Own Images)",
      ],
    },
  ],
  "/supply-chain/licences": {
    counts: { allowed: 1204, excepted: 1, unlisted: 0, unknown: 18, denied: 1 },
    rows: [
      {
        name: "ghostscript",
        version: "10.0.0",
        purl: "pkg:deb/debian/ghostscript@10.0.0",
        licences: ["AGPL-3.0-or-later"],
        verdict: "denied",
        until: null,
        servers: 1,
        uses: ["shop-print-1"],
      },
    ],
    more: 0,
  },
  "/supply-chain/licence-exceptions": [
    {
      id: "l1",
      component: "mongodb-*",
      licence: "SSPL-1.0",
      reason: "Used inside the company only",
      expiresAt: ago(-24 * 90),
      expired: false,
      createdAt: ago(300),
      createdBy: "ada",
    },
  ],
  "/supply-chain/vex": [
    {
      id: "v1",
      vulnerability: "CVE-2026-1000",
      product: "registry.example.com/team/web",
      package: "pkg:deb/debian/openssl",
      status: "not_affected",
      justification: "vulnerable_code_not_in_execute_path",
      detail: "The server mode is not used.",
      author: "ada",
      statedAt: ago(40),
      expiresAt: ago(-24 * 120),
      createdAt: ago(40),
      createdBy: "ada",
      current: true,
      applied: 2,
      pending: 1,
    },
    {
      id: "v2",
      vulnerability: "CVE-2026-1000",
      product: "registry.example.com/team/web",
      package: "pkg:deb/debian/openssl",
      status: "under_investigation",
      justification: "",
      detail: "",
      author: "ada",
      statedAt: ago(80),
      expiresAt: ago(-24 * 120),
      createdAt: ago(80),
      createdBy: "ada",
      current: false,
      applied: 0,
      pending: 0,
    },
  ],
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
  const sent = [],
    asked = [];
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
    if (p.startsWith("/supply-chain") && request.method() !== "GET") {
      sent.push([request.method(), p, request.postDataJSON()]);
      return route.fulfill({
        json: p.endsWith("/import") ? { added: 2, known: 1, skipped: 0 } : {},
      });
    }
    if (p === "/supply-chain/components") asked.push(url.search);
    if (p === "/events") return route.abort();
    if (p in answers) return route.fulfill({ json: answers[p] });
    return route.fulfill({ status: 404, json: { error: "Not found" } });
  });
  const page = await context.newPage();
  page.on("pageerror", (e) => errors.push(e.message));
  await page.goto("http://wmi.test/#Supply%20chain");
  await page
    .locator("h1:visible", { hasText: "Supply Chain" })
    .first()
    .waitFor();
  await page
    .getByRole("table", { name: "Images" })
    .getByText("postgres:16.4")
    .waitFor();
  return { page, sent, asked, context };
}
const shoot = async (page, name) => {
  if (!shots) return;
  await page.waitForTimeout(300);
  await page.screenshot({
    path: path.join(shots, "supply-chain-" + name + ".png"),
  });
};
// A field's hint is a button that carries its label too.
const field = (scope, label) =>
  scope.locator("input, select, textarea").and(scope.getByLabel(label));
const over = (page) =>
  page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
const tab = async (page, name) => {
  await page.getByRole("tab", { name, exact: true }).click();
  await page.getByRole("tabpanel").waitFor();
};

try {
  const { page, sent, asked, context } = await start(1440, 1000);
  await shoot(page, "images");
  const row = (table, text) =>
    page
      .getByRole("table", { name: table })
      .getByRole("row")
      .filter({ hasText: text });
  // What was not checked is not called unsigned, and says why.
  await row("Images", "local-build").getByText("Not Checked").waitFor();
  assert.equal(
    await row("Images", "local-build").getByText("Unsigned").count(),
    0,
  );
  await row("Images", "vendor/agent").getByText("No More Updates").waitFor();
  await row("Images", "team/web")
    .getByRole("button", { name: /^Details/ })
    .click();
  const details = page.getByRole("dialog", {
    name: "registry.example.com/team/web:1.4.0",
  });
  await details.getByText("https://git.example.com/team/web").last().waitFor();
  await shoot(page, "details");
  await page.keyboard.press("Escape");
  await field(page, "Show images").selectOption("base");
  assert.equal(await row("Images", "postgres").count(), 0);
  await field(page, "Show images").selectOption("");

  await tab(page, "Components");
  await field(page, "Search components").fill("pkg:npm/lodash");
  await page.getByText("Built Only").waitFor();
  await page.waitForFunction(() => true);
  for (let i = 0; i < 50 && !asked.some((q) => q.includes("purl=")); i++)
    await page.waitForTimeout(100);
  assert.ok(
    asked.some((q) => q.includes("purl=pkg%3Anpm%2Flodash")),
    asked.join(" "),
  );
  await shoot(page, "components");

  // A new rule warns unless someone chooses to block.
  await tab(page, "Rules");
  await row("Decisions", "container worker").getByText("not signed").waitFor();
  // A rule from before signers were required says that it is not enforced.
  await page.getByRole("alert").getByText("Base Images").waitFor();
  await row("Deployment rules", "Base Images")
    .getByText("Needs Signers")
    .waitFor();
  await shoot(page, "rules");
  await page.getByRole("button", { name: "Add Rule" }).click();
  let form = page.getByRole("dialog", { name: "Add Rule" });
  assert.equal(await field(form, "If Not Met").inputValue(), "warn");
  await field(form, "Name").fill("Vendors");
  await field(form, "Images").fill("registry.example.com/vendor/*\n");
  await form.getByRole("button", { name: "Save Rule" }).click();
  await form.getByText("Choose who must have signed the images.").waitFor();
  await field(form, "Pipelines").check();
  await field(form, "Identity").fill("https://git.example.com/vendor/*");
  await field(form, "Issuer").fill("https://git.example.com");
  await shoot(page, "add-rule");
  await form.getByRole("button", { name: "Save Rule" }).click();
  await form.waitFor({ state: "hidden" });
  const saved = sent.pop();
  assert.deepEqual(saved.slice(0, 2), ["PUT", "/supply-chain/rules"]);
  assert.equal(saved[2].rules.length, 3);
  assert.deepEqual(saved[2].rules[2].images, ["registry.example.com/vendor/*"]);
  assert.equal(saved[2].rules[2].signers[0].root, "r2");
  await page.getByRole("button", { name: "Trust Signer" }).click();
  form = page.getByRole("dialog", { name: "Trust Signer" });
  await field(form, "Name").fill("Vendor");
  await field(form, "Public Key").fill("-----BEGIN PUBLIC KEY-----");
  await shoot(page, "trust-signer");
  await form.getByRole("button", { name: "Save Signer" }).click();
  await form.waitFor({ state: "hidden" });
  assert.deepEqual(sent.pop().slice(0, 2), ["POST", "/supply-chain/roots"]);

  // What starts outside a deployment: which agents watch, and an exception
  // that needs a reason.
  const starts = "Starts outside a deployment, by Server";
  await row(starts, "web-02").getByText("Not Watching").waitFor();
  await row(starts, "web-01")
    .getByRole("button", { name: "Allow on This Server" })
    .click();
  form = page.getByRole("dialog", { name: "Allow an Image" });
  const allow = form.getByRole("button", { name: "Allow Image" });
  assert.ok(await allow.isDisabled());
  await field(form, "Reason").fill("Vendor image, checked by hand");
  await shoot(page, "allow-image");
  await allow.click();
  await form.waitFor({ state: "hidden" });
  assert.deepEqual(sent.pop(), [
    "POST",
    "/supply-chain/starts/allowed",
    {
      environmentId: "e1",
      imageId: "sha256:" + "d".repeat(64),
      reason: "Vendor image, checked by hand",
    },
  ]);
  await row(starts, "web-01")
    .getByRole("button", { name: "Stop Allowing" })
    .click();
  await page
    .getByRole("alertdialog")
    .or(page.getByRole("dialog"))
    .getByRole("button", { name: "Stop Allowing" })
    .click();
  for (let i = 0; i < 50 && !sent.length; i++) await page.waitForTimeout(100);
  assert.equal(sent.pop()[0], "DELETE");

  await tab(page, "Licences");
  await page.getByText("It is not legal advice.").waitFor();
  await shoot(page, "licences");
  await row("Licences", "ghostscript")
    .getByRole("button", { name: /Add Exception/ })
    .click();
  form = page.getByRole("dialog", { name: "Add Licence Exception" });
  assert.equal(await field(form, "Licence").inputValue(), "AGPL-3.0-or-later");
  await field(form, "Reason").fill("Runs alone, and is not changed");
  await form.getByRole("button", { name: "Add Exception" }).click();
  await form.waitFor({ state: "hidden" });
  assert.equal(sent.pop()[2].component, "ghostscript");

  await tab(page, "VEX");
  await row("VEX statements", "CVE-2026-1000")
    .getByText("1 waiting for approval")
    .waitFor();
  assert.equal(await row("VEX statements", "CVE-2026-1000").count(), 1);
  await field(page, "Show replaced statements").check();
  assert.equal(await row("VEX statements", "CVE-2026-1000").count(), 2);
  await shoot(page, "vex");
  await field(page, "VEX document").setInputFiles({
    name: "vex.json",
    mimeType: "application/json",
    buffer: Buffer.from("{}"),
  });
  await page.getByText("2 added, 1 known already").waitFor();
  await page.getByRole("button", { name: "Add Statement" }).click();
  form = page.getByRole("dialog", { name: "Add VEX Statement" });
  await field(form, "Vulnerability").fill("CVE-2026-2000");
  await field(form, "Image").fill("registry.example.com/team/web");
  await field(form, "Why").selectOption("component_not_present");
  await shoot(page, "add-statement");
  await form.getByRole("button", { name: "Add Statement" }).click();
  await form.waitFor({ state: "hidden" });
  assert.equal(sent.pop()[2].status, "not_affected");

  await tab(page, "Settings");
  await field(page, "Operating Systems").fill("debian 12");
  await page.getByRole("button", { name: "Save Settings" }).click();
  await page.getByText("needs a release and a date").waitFor();
  await field(page, "Operating Systems").fill("debian 12 2028-06-30");
  await field(page, "Images Without a Rule").selectOption("block");
  await field(page, "Containers That Start Outside a Deployment").selectOption(
    "stop",
  );
  await page.getByRole("button", { name: "Save Settings" }).click();
  await page.getByText("Settings saved.").waitFor();
  const settings = sent.pop()[2];
  assert.deepEqual(settings.releases, [
    { system: "debian 12", ends: "2028-06-30" },
  ]);
  assert.equal(settings.otherImages, "block");
  assert.equal(settings.starts, "stop");
  await shoot(page, "settings");
  assert.ok((await over(page)) <= 0);
  await context.close();

  // A viewer reads, and is offered nothing that changes anything.
  const viewer = await start(1440, 900, "viewer", "light");
  await shoot(viewer.page, "viewer-light");
  assert.equal(
    await viewer.page.getByRole("tab", { name: "Settings" }).count(),
    0,
  );
  for (const name of ["Rules", "Licences", "VEX"]) {
    await tab(viewer.page, name);
    await viewer.page
      .getByRole("tabpanel")
      .getByRole("table")
      .first()
      .waitFor();
    for (const button of [
      /^Add /,
      /^Trust /,
      /^Import/,
      /^Edit/,
      /^Remove/,
      /^Allow/,
    ])
      assert.equal(
        await viewer.page
          .getByRole("tabpanel")
          .getByRole("button", { name: button })
          .count(),
        0,
        `${name} offers ${button}`,
      );
  }
  await viewer.context.close();

  const phone = await start(320, 700);
  await phone.page.locator("table[data-cards]").waitFor();
  await shoot(phone.page, "phone");
  for (const name of [
    "Images",
    "Components",
    "Rules",
    "Licences",
    "VEX",
    "Settings",
  ]) {
    await tab(phone.page, name);
    await phone.page.waitForTimeout(200);
    assert.ok(
      (await over(phone.page)) <= 0,
      name + " scrolls sideways at 320 px",
    );
  }
  await phone.context.close();
  assert.deepEqual(errors, []);
  console.log("ok  supply chain");
} finally {
  await browser.close();
}
