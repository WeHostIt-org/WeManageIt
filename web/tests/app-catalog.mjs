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
  risks: [],
  reviewed: { manifest: "a".repeat(64), plan: "b".repeat(64) },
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
  sso: { provider: "" },
  database: {
    install: "i9",
    host: "postgres-db-1",
    name: "app_documents",
    network: "postgres_default",
  },
};
// An app nobody signed that asks for labels a proxy reads.
const board = {
  source: "c1",
  catalog: "Team Apps",
  id: "team-board",
  name: "Team Board",
  version: "1.4.0",
  summary: "Cards and lists for a team",
  icon: "box",
  licence: "MIT",
  maintainer: "Example Team",
  signed: false,
  warnings: 1,
  installed: 0,
  categories: ["tasks"],
};
const labels = {
  id: "proxy-labels:web:1f0c",
  code: "proxy-labels",
  service: "web",
  level: "danger",
  detail: "Sets labels a proxy reads, so it can take over host names",
  items: [
    "traefik.enable=true",
    "traefik.http.routers.board.rule=Host(`board.example.com`)",
  ],
};
const answers = {
  "/app-catalog": {
    apps: [
      ...f.cards.map((c) =>
        ["paperless-ngx", "freshrss"].includes(c.id)
          ? { ...c, installed: 1 }
          : c,
      ),
      board,
    ],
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
      serial: 12,
      publishedAt: at,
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
    providers: [{ id: "idp|1", name: "Accounts", label: "OpenID Connect" }],
    databases: [
      { id: "i9", name: "postgres", engine: "postgres", app: "PostgreSQL 17" },
      { id: "i8", name: "maria", engine: "mariadb", app: "MariaDB 11" },
    ],
    address: "192.0.2.10",
    monitors: true,
    backups: true,
  },
  "/app-catalog/apps/official/paperless-ngx": paperless,
  "/app-catalog/apps/c1/team-board": {
    ...board,
    manifest: {
      ...paperless.manifest,
      ...board,
      description: "",
      variables: [],
      backup: { volumes: [], dumps: [] },
    },
    inspection: { ...paperless.inspection, risks: [labels] },
    origin: "",
    sha256: "a".repeat(64),
    text: "",
  },
  "/app-catalog/apps/c1/team-board/review": review("Install Team Board", {
    changes: [
      {
        name: "team-board",
        kind: "Stack",
        effect: "create",
        detail: "1 service",
      },
      {
        name: "board.example.com",
        kind: "Proxy Host Rule",
        effect: "create",
        detail: "",
      },
    ],
    effects: [],
    prerequisites: [
      {
        label: "Signature",
        state: "warning",
        detail:
          "This app is not signed, so nothing proves who wrote it or that it is what they published. Check its source before you go on",
      },
    ],
    risks: [{ ...labels, accepted: false }],
  }),
  "/app-catalog/apps/c1/team-board/install": { id: "i4", jobId: "j2" },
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
    signOn: {
      provider: "Accounts",
      issuer: "https://id.example.com/documents/",
      discovery: "https://id.example.com/documents/config",
      clientId: "client-of-documents",
    },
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
    allowUnsigned: false,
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
  // What was reviewed goes back, so Core can refuse a changed app.
  assert.deepEqual(page.sent[0].body.reviewed, {
    manifest: "a".repeat(64),
    plan: "b".repeat(64),
  });
  await page.close();
});

await t.check(
  "an identity provider registers the app, and what it fills in is not asked",
  async () => {
    const setting = (name, label, type) => ({
      ...paperless.manifest.variables[0],
      name,
      label,
      type,
      default: "",
      required: false,
      options: [],
      advanced: false,
    });
    const signing = {
      ...paperless,
      manifest: {
        ...paperless.manifest,
        variables: [
          paperless.manifest.variables[0],
          setting("SSO_ID", "Client ID", "text"),
          setting("SSO_SECRET", "Client Secret", "secret"),
        ],
        sso: {
          protocol: "oidc",
          redirectUris: ["${APP_URL}/login"],
          variables: [],
          note: "",
          fills: {
            enabled: "",
            issuer: "",
            discovery: "",
            clientId: "SSO_ID",
            clientSecret: "SSO_SECRET",
          },
        },
      },
    };
    const page = await t.open("catalog", {
      ...answers,
      "/app-catalog/apps/official/paperless-ngx": signing,
    });
    await page
      .getByRole("button", { name: /Install Paperless-ngx/ })
      .first()
      .click();
    const dialog = page.getByRole("dialog");
    await dialog.getByLabel("Client ID", { exact: true }).waitFor();
    await dialog
      .getByLabel("Single Sign-On", { exact: true })
      .selectOption("idp|1");
    assert.equal(
      await dialog.getByLabel("Client ID", { exact: true }).count(),
      0,
    );
    await dialog
      .getByLabel("Single Sign-On", { exact: true })
      .scrollIntoViewIfNeeded();
    await t.shot(page, "app-catalog-sign-on");
    await dialog.getByRole("button", { name: "Review", exact: true }).click();
    await dialog.getByText("each pinned by its digest").waitFor();
    await dialog.getByRole("button", { name: /^Install/ }).click();
    await page
      .getByText(/Installing/)
      .first()
      .waitFor();
    assert.deepEqual(page.sent[0].body.options.sso, { provider: "idp|1" });
    await page.close();
  },
);

await t.check("an app can share an installed database server", async () => {
  const page = await t.open("catalog", {
    ...answers,
    "/app-catalog/apps/official/paperless-ngx": {
      ...paperless,
      manifest: {
        ...paperless.manifest,
        database: { engine: "postgres", unused: [] },
      },
    },
  });
  await page
    .getByRole("button", { name: /Install Paperless-ngx/ })
    .first()
    .click();
  const dialog = page.getByRole("dialog");
  const field = dialog.getByLabel("Database", { exact: true });
  await field.waitFor();
  assert.deepEqual(await field.locator("option").allTextContents(), [
    "Its Own",
    "postgres (PostgreSQL 17)",
  ]);
  await field.selectOption("i9");
  await field.scrollIntoViewIfNeeded();
  await t.shot(page, "app-catalog-database");
  await dialog.getByRole("button", { name: "Review", exact: true }).click();
  await dialog.getByText("each pinned by its digest").waitFor();
  await dialog.getByRole("button", { name: /^Install/ }).click();
  await page
    .getByText(/Installing/)
    .first()
    .waitFor();
  assert.equal(page.sent[0].body.options.database.install, "i9");
  await page.close();
});

await t.check(
  "an unsigned app says so, and each risk is accepted on the review",
  async () => {
    const page = await t.open("catalog", answers);
    await page.getByLabel("Search apps").fill("board");
    await page.getByText("Not Signed").waitFor();
    await page.getByRole("button", { name: "Install Team Board" }).click();
    const dialog = page.getByRole("dialog");
    await dialog.getByText("Not Signed").waitFor();
    await dialog.getByText(/lists the risk to accept/).waitFor();
    await dialog.getByRole("button", { name: "Review", exact: true }).click();
    await dialog.getByText(/nothing proves who wrote it/).waitFor();
    // Every label is on the page, not only their number.
    for (const item of labels.items) await dialog.getByText(item).waitFor();
    const go = dialog.getByRole("button", { name: /^Install/ });
    assert.equal(await go.isDisabled(), true);
    await t.shot(page, "app-catalog-risks");
    await dialog.getByRole("checkbox", { name: /Sets labels/ }).check();
    await go.click();
    await page
      .getByText(/Installing/)
      .first()
      .waitFor();
    assert.deepEqual(page.sent[0].body.accept, [labels.id]);
    await page.close();
  },
);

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
    await page.getByText("client-of-documents").waitFor();
    await page.getByText("app_documents on postgres-db-1").waitFor();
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
    await page.getByText(/Serial 12/).waitFor();
    await t.shot(page, "app-catalog-catalogs");
    await page.getByRole("tab", { name: "Tenants" }).click();
    await page.getByText("Example Studio").first().waitFor();
    await t.shot(page, "app-catalog-tenants");
    await page.getByRole("button", { name: "Edit every tenant" }).click();
    const unsigned = page.getByLabel("Allow apps that are not signed");
    assert.equal(await unsigned.isChecked(), false);
    await unsigned.check();
    await page.getByRole("button", { name: "Save" }).click();
    await page.getByRole("dialog").waitFor({ state: "detached" });
    assert.equal(page.sent[0].body.allowUnsigned, true);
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
