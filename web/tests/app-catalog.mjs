// The App catalog in a real browser, no Core needed (see harness.mjs): the
// catalog and its filter, an install with its review, an installed app with
// drift, an uninstall that keeps data unless asked, and the phone layout.
//
//   node tests/app-catalog.mjs
import assert from "node:assert/strict";
import { fixture, src, start } from "./harness.mjs";

const t = await start({
  name: "app-catalog",
  imports: `import AppCatalog from ${src("modules/appcatalog/AppCatalog")};`,
  pages: `{ catalog: () => <AppCatalog environments={[{ id: "s1", name: "apps-01", endpoint: "agent://s1", tags: [], kind: "docker" }]} /> }`,
});

const f = fixture("app-catalog");
const paperless = f["paperless-ngx"];
const at = "2026-12-20T09:30:00Z";
const step = (key, label, state, detail, ref = "") => ({
  key,
  label,
  state,
  detail,
  ref,
  at,
});
const installation = (id, app, name, extra = {}) => ({
  id,
  source: "official",
  app: app.id,
  appName: app.name,
  icon: app.icon,
  environmentId: "s1",
  server: "apps-01",
  name,
  state: "active",
  message: "",
  version: app.version,
  latest: "",
  url: `https://${name}.example.com`,
  tile: true,
  health: {
    state: "healthy",
    detail: "All containers run",
    running: 3,
    containers: 3,
  },
  steps: [
    step("secrets", "Secrets", "done", "3 kept sealed, 3 of them generated"),
    step("deploy", "Containers", "done", `3 services as the Stack ${name}`),
    step("health", "Health", "done", "Every container runs"),
    step(
      "domain",
      "Domain",
      "done",
      `${name}.example.com to http://192.0.2.10:8010`,
    ),
    step("monitor", "Monitor", "done", `Checks https://${name}.example.com`),
    step("backup", "Backup", "done", "Backs up to primary, 0 3 * * *"),
    step("tile", "Start Page", "done", "Shown on the Start page"),
  ],
  jobId: "",
  execution: "succeeded",
  createdBy: "alex",
  createdAt: at,
  updatedAt: at,
  ...extra,
});
const freshrss = f.cards.find((c) => c.id === "freshrss");
const one = installation("i1", paperless, "documents");
const list = [
  one,
  installation("i2", freshrss, "feeds", {
    latest: "2.99.0",
    health: {
      state: "unhealthy",
      detail: "1 of 2 containers run",
      running: 1,
      containers: 2,
    },
  }),
];
// What Core's review answers (lib/review.ts).
const review = (action, r) => ({
  action,
  target: [
    { label: "Server", value: "apps-01" },
    { label: "App", value: "Paperless-ngx 3.6.3" },
  ],
  total: r.changes.length,
  hidden: 0,
  prerequisites: [],
  access: [],
  notifies: [],
  runs: "An execution starts at once",
  blocked: false,
  ...r,
  changes: r.changes.map((c) => ({ where: "apps-01", ...c })),
});
const options = {
  address: "192.0.2.10",
  domain: {
    mode: "router",
    host: "documents.example.com",
    router: "proxy/1",
    network: "",
    entryPoint: "",
    certResolver: "",
  },
  monitor: { enabled: true, alerters: [] },
  backup: { repositoryId: "r1", schedule: "0 3 * * *", timezone: "UTC" },
  tile: true,
  limits: true,
};
const answers = {
  "/app-catalog": {
    apps: f.cards.map((c) =>
      ["paperless-ngx", "freshrss"].includes(c.id) ? { ...c, installed: 1 } : c,
    ),
    categories: f.categories,
    formats: f.formats,
  },
  "/app-catalog/installations": list,
  "/app-catalog/sources": [
    {
      id: "c1",
      name: "Team Apps",
      kind: "git",
      url: "",
      repositoryId: "g1",
      path: "",
      publicKey: "key",
      allowPrivate: false,
      enabled: true,
      version: 1,
      apps: 6,
      syncedAt: at,
      checkedAt: at,
      error: "",
      revision: "4f2a9c1",
      skipped: [
        {
          id: "old-app",
          reason:
            "compose: build is not allowed: apps run published images and never build them",
        },
      ],
    },
  ],
  "/app-catalog/options": {
    routers: [{ id: "proxy/1", name: "Edge Proxy", label: "Edge Proxy" }],
    address: "192.0.2.10",
    monitors: true,
    backups: true,
  },
  "/app-catalog/apps/official/paperless-ngx": paperless,
  "/backup-repositories": [{ id: "r1", name: "primary" }],
  "/app-catalog/apps/official/paperless-ngx/review": review(
    "Install Paperless-ngx",
    {
      changes: [
        {
          name: "paperless",
          kind: "Stack",
          effect: "create",
          detail: "3 services",
        },
        {
          name: "Paperless-ngx (paperless)",
          kind: "Monitor",
          effect: "create",
          detail: "Checks the app every minute",
        },
      ],
      effects: ["Anyone who reaches apps-01 can open the app's ports."],
      prerequisites: [
        { label: "Server", state: "met", detail: "apps-01 is a Docker server" },
        {
          label: "Images",
          state: "met",
          detail: "3 images, each pinned by its digest",
        },
      ],
    },
  ),
  "/app-catalog/apps/official/paperless-ngx/install": { id: "i3", jobId: "j1" },
  "/app-catalog/installations/i1": {
    ...one,
    stackId: "st1",
    notes: paperless.manifest.notes,
    values: { HTTP_PORT: "8010" },
    secrets: ["ADMIN_PASSWORD", "DB_PASSWORD", "SECRET_KEY"],
    options,
    manifest: paperless.manifest,
    inspection: paperless.inspection,
    drift: [
      {
        step: "monitor",
        label: "Monitor",
        detail: "The monitor was removed",
        repairable: true,
      },
    ],
    nextNotes: [],
  },
  "/app-catalog/installations/i1/uninstall/review": review(
    "Uninstall documents",
    {
      changes: [
        {
          name: "documents",
          kind: "Stack",
          effect: "remove",
          detail: "Its containers and networks",
        },
      ],
      effects: ["Its volumes stay on the server."],
      prerequisites: [],
    },
  ),
  "/app-catalog/tenants": {
    default: { tenantId: 0, tenant: "", mode: "none", apps: [] },
    tenants: [
      {
        tenantId: 2,
        tenant: "Example Studio",
        mode: "listed",
        apps: ["official/freshrss"],
      },
    ],
  },
  "/tenants": [{ id: 2, name: "Example Studio" }],
};

await t.check("the catalog lists the apps and filters them", async () => {
  const page = await t.open("catalog", answers);
  await page.getByText("Paperless-ngx").first().waitFor();
  await t.shot(page, "app-catalog-apps");
  await page.getByLabel("Search apps").fill("feed");
  await page.getByText("FreshRSS").first().waitFor();
  assert.equal(await page.getByText("Paperless-ngx").count(), 0);
  await page.close();
});

await t.check("an install is reviewed before it starts", async () => {
  const page = await t.open("catalog", answers);
  await page
    .getByRole("button", { name: /Install Paperless-ngx/ })
    .first()
    .click();
  const dialog = page.getByRole("dialog");
  await dialog.getByText("Settings", { exact: true }).waitFor();
  await t.shot(page, "app-catalog-install");
  await dialog.getByRole("button", { name: "Review", exact: true }).click();
  await dialog.getByText("each pinned by its digest").waitFor();
  assert.equal(page.sent.length, 0, "nothing ran before the review");
  await t.shot(page, "app-catalog-review");
  await dialog.getByRole("button", { name: /^Install/ }).click();
  await page.waitForFunction(() => true);
  await page
    .getByText(/Installing/)
    .first()
    .waitFor();
  assert.equal(
    page.sent[0].to,
    "POST /app-catalog/apps/official/paperless-ngx/install",
  );
  assert.equal(page.sent[0].body.environmentId, "s1");
  await page.close();
});

await t.check(
  "an installed app shows drift, and data stays by default",
  async () => {
    const page = await t.open("catalog", answers);
    await page.getByRole("tab", { name: /Installed/ }).click();
    await page.getByText("feeds").first().waitFor();
    await t.shot(page, "app-catalog-installed");
    await page
      .getByRole("button", { name: "documents", exact: true })
      .first()
      .click();
    await page.getByText("The monitor was removed").waitFor();
    await t.shot(page, "app-catalog-app", { fullPage: true });
    await page.getByRole("button", { name: "More" }).click();
    await page.getByRole("menuitem", { name: "Uninstall" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    await t.shot(page, "app-catalog-uninstall");
    for (const box of await dialog.getByRole("checkbox").all())
      if (
        /data|volume/i.test(
          (await box.evaluate((e) => e.closest("label")?.textContent)) ?? "",
        )
      )
        assert.equal(await box.isChecked(), false);
    await page.close();
  },
);

await t.check(
  "catalogs name what they left out, and tenants what they get",
  async () => {
    const page = await t.open("catalog", answers);
    await page.getByRole("tab", { name: /Catalogs/ }).click();
    await page.getByText("Team Apps").first().waitFor();
    await t.shot(page, "app-catalog-catalogs");
    await page.getByRole("tab", { name: "Tenants" }).click();
    await page.getByText("Example Studio").first().waitFor();
    await t.shot(page, "app-catalog-tenants");
    await page.close();
  },
);

await t.check("no page scrolls sideways on a phone", async () => {
  const page = await t.open("catalog", answers, { width: 390, height: 844 });
  await page.getByText("Paperless-ngx").first().waitFor();
  await t.shot(page, "app-catalog-phone");
  for (const tab of ["Installed", "Catalogs", "Tenants"]) {
    await page.getByRole("tab", { name: new RegExp(tab) }).click();
    await page.waitForTimeout(200);
    const wide = await page.evaluate(
      () => document.documentElement.scrollWidth - innerWidth,
    );
    assert.ok(wide <= 0, `${tab} is ${wide}px too wide`);
  }
  await page.close();
});

await t.finish();
