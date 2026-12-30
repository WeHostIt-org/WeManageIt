import { chromium, expect } from "@playwright/test";
import { spawn } from "node:child_process";
import assert from "node:assert/strict";
import {
  fieldLabel,
  openPage,
  openArea,
  accountMenu,
  createWorkspace,
  control,
} from "./support.mjs";

// Backup policies and repositories on the Backups page. Repositories use the
// real server; the agent-managed server and the policy answers are fixtures,
// since backups themselves are covered by Go tests with a real agent and
// restic.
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
// Route fixtures need requests to reach the page, not the service worker,
// which is checked in its own context below.
const context = await browser.newContext({
  viewport: { width: 1440, height: 1000 },
  serviceWorkers: "block",
});
const page = await context.newPage();
const errors = [];
// The notice on the page, not the regions only screen readers hear.
const notice = () => page.locator('.notice[role="status"]');
page.on("pageerror", (e) => errors.push(e.message));
async function request(route, method = "GET", data) {
  const r = await context.request.fetch(base + "/api" + route, {
    method,
    data,
    headers: { "X-WMI-Request": "1" },
  });
  return { status: r.status(), body: await r.json().catch(() => null) };
}
const json = (route, body, status = 200) =>
  route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
try {
  await page.goto(base);
  await page.getByLabel(control("Setup token")).fill(token);
  await page.getByLabel(fieldLabel("Username")).fill("backup-admin");
  await page
    .getByLabel(fieldLabel("Password"))
    .fill("browser-backup-password-2026");
  await createWorkspace(page);
  // An agent-managed server in the environment list.
  const storage = {
    id: "22222222-3333-4444-8555-666666666666",
    name: "storage-01",
    endpoint: "agent://22222222-3333-4444-8555-666666666666",
    tags: [],
    hasTLS: true,
    kind: "docker",
  };
  // Two servers the former built-in Proxmox Backup Server integration kept,
  // waiting to be carried over to the built-in page.
  await page.route(/\/api\/proxmox-pbs-migration$/, (route) =>
    route.fulfill({
      json: {
        pluginInstalled: false,
        pluginConnections: 0,
        legacyServers: 2,
        waiting: 2,
        servers: 0,
        fromPlugin: 0,
        fromCore: 0,
      },
    }),
  );
  await page.route(/\/api\/environments$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const res = await route.fetch();
    json(route, [...(await res.json()), storage]);
  });
  const policies = [];
  let saved = null;
  let previewed = null;
  let ran = false;
  await page.route(/\/api\/backup-policies(\/.*)?$/, (route) => {
    const req = route.request();
    const path = new URL(req.url()).pathname;
    if (path.endsWith("/review"))
      return json(route, {
        action: "",
        target: [],
        changes: [],
        total: 0,
        hidden: 0,
        prerequisites: [],
        access: [],
        notifies: [],
        effects: [],
        runs: "",
        blocked: false,
      });
    if (path.endsWith("/preview")) {
      previewed = JSON.parse(req.postData());
      return json(route, [
        { source: "files", kind: "path", target: "/srv/app", protected: true },
        {
          source: "files",
          kind: "path",
          target: "/missing",
          protected: false,
          reason: "Not found on this server",
        },
        { source: "volumes", kind: "volume", target: "db", protected: true },
        {
          source: "volumes",
          kind: "volume",
          target: "logs",
          protected: false,
          reason: "Left out by the policy",
        },
        {
          source: "database",
          kind: "command",
          target: "db.sql",
          protected: true,
        },
      ]);
    }
    if (path.endsWith("/run")) {
      ran = true;
      return json(
        route,
        { id: "33333333-4444-4555-8666-777777777777", state: "pending" },
        202,
      );
    }
    if (req.method() === "POST") {
      saved = JSON.parse(req.postData());
      policies.push({
        id: "44444444-5555-4666-8777-888888888888",
        name: saved.name,
        environmentId: storage.id,
        server: storage.name,
        enabled: true,
        sources: saved.sources,
        excludes: saved.excludes,
        hooks: saved.hooks,
        envKeys: Object.keys(saved.env),
        destinations: saved.destinations.map((d) => ({
          ...d,
          name: "primary",
        })),
        schedule: saved.schedule,
        timezone: saved.timezone,
        nextRun: "2026-10-11T06:00:00Z",
        lastRun: {
          id: "r1",
          jobId: "",
          trigger: "manual",
          status: "partial",
          error: "1 of the policy's sources were skipped",
          startedAt: "2026-10-10T06:00:00Z",
          finishedAt: "2026-10-10T06:01:00Z",
          added: ["db"],
          removed: [],
        },
        version: 1,
      });
      return json(route, {
        id: policies[0].id,
        version: 1,
        warnings: [
          "The repository primary is empty; the first backup creates it",
        ],
      });
    }
    if (path.endsWith(policies[0]?.id ?? "-")) {
      return json(route, {
        ...policies[0],
        runs: [
          {
            ...policies[0].lastRun,
            result: {
              destinations: [
                {
                  name: "primary",
                  status: "succeeded",
                  snapshots: [{ status: "saved", bytesAdded: 2048 }],
                },
              ],
            },
          },
        ],
      });
    }
    return json(route, policies);
  });
  await page.route(/\/api\/jobs\/33333333-4444-4555-8666-777777777777$/, (r) =>
    json(r, {
      id: "33333333-4444-4555-8666-777777777777",
      kind: "backup.run",
      resource: "backup-policy:x",
      label: "Back up nightly",
      actor: "backup-admin",
      state: "running",
      createdAt: new Date().toISOString(),
      output: "Backing up nightly on storage-01.\n",
    }),
  );
  await page.reload();
  await openArea(page, "Backup & Recovery");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Backups", exact: true })
    .click();

  // Backups opens on its overview; with nothing yet, it says so.
  await expect(page.getByRole("tab", { name: "Overview" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect(page.getByText("No Server backups yet")).toBeVisible();
  // Without a repository, the policy tab sends you to add one.
  await page.getByRole("tab", { name: "Policies" }).click();
  await expect(
    page.getByRole("heading", { name: "No Backup Policies Yet" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Add a repository" }).first().click();
  await expect(page.getByRole("tab", { name: "Repositories" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await page
    .getByRole("button", { name: control("Add repository") })
    .first()
    .click();
  let dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Name")).fill("primary");
  await dialog
    .getByLabel(control("Kind"))
    .selectOption({ label: "Other restic repository" });
  await dialog
    .getByLabel(fieldLabel("Repository"))
    .fill("s3:https://s3.example.test/backups");
  await dialog.getByLabel(fieldLabel("Password")).fill("repository-password");
  await dialog.getByRole("button", { name: "Add variable" }).first().click();
  await dialog.getByLabel(control("Variable 1 name")).fill("AWS_ACCESS_KEY_ID");
  await dialog
    .getByLabel(control("Variable AWS_ACCESS_KEY_ID value"))
    .fill("key-id");
  await dialog.getByRole("button", { name: "Save repository" }).click();
  const repositories = page.getByRole("table", { name: "Repositories" });
  await expect(repositories).toContainText("Password set");
  await expect(repositories).toContainText("AWS_ACCESS_KEY_ID");
  // Editing keeps the write-only password and variable.
  await page.getByRole("button", { name: "Edit primary" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel(fieldLabel("Password"))).toHaveAttribute(
    "placeholder",
    "Saved · leave empty to keep",
  );
  await expect(
    dialog.getByLabel(control("Variable AWS_ACCESS_KEY_ID value")),
  ).toHaveValue("");
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(dialog).toHaveCount(0);
  const [repo] = (await request("/backup-repositories")).body;
  assert.equal(repo.hasPassword, true);
  assert.deepEqual(repo.envKeys, ["AWS_ACCESS_KEY_ID"]);
  assert.equal(repo.version, 2);

  // S3-compatible storage by its fields, with write-only keys.
  await page
    .getByRole("button", { name: control("Add repository") })
    .first()
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Name")).fill("s3-archive");
  await expect(dialog.getByLabel(control("Kind"))).toHaveValue("s3");
  await dialog
    .getByLabel(control("Service"))
    .selectOption({ label: "Cloudflare R2" });
  await dialog
    .getByLabel(control("Endpoint"))
    .fill("https://acct.r2.cloudflarestorage.com");
  await dialog.getByLabel(control("Bucket")).fill("company-backups");
  await dialog.getByLabel(control("Prefix")).fill("storage-01");
  await dialog.getByLabel(fieldLabel("Access key ID")).fill("r2-key-id");
  await dialog.getByLabel(fieldLabel("Secret access key")).fill("r2-secret");
  await dialog.getByLabel(fieldLabel("Password")).fill("archive-password");
  await dialog.getByLabel(control("Deletions")).selectOption("object-lock");
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(repositories).toContainText(
    "s3:https://acct.r2.cloudflarestorage.com/company-backups/storage-01",
  );
  await expect(repositories).toContainText("S3-compatible storage");
  const archive = (await request("/backup-repositories")).body.find(
    (r) => r.name === "s3-archive",
  );
  assert.equal(archive.kind, "s3");
  assert.equal(archive.immutability, "object-lock");
  await expect(
    repositories.getByRole("row", { name: /s3-archive/ }),
  ).toContainText("Object lock");
  assert.deepEqual(archive.envKeys, [
    "AWS_ACCESS_KEY_ID",
    "AWS_SECRET_ACCESS_KEY",
  ]);
  await page.getByRole("button", { name: "Edit s3-archive" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel(control("Bucket"))).toHaveValue(
    "company-backups",
  );
  await expect(
    dialog.getByLabel(fieldLabel("Secret access key")),
  ).toHaveAttribute("placeholder", "Saved · leave empty to keep");
  await dialog.getByRole("button", { name: control("Cancel") }).click();

  // An SFTP server with its host key, signing in with a password.
  await page
    .getByRole("button", { name: control("Add repository") })
    .first()
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Name")).fill("sftp-nas");
  await dialog
    .getByLabel(control("Kind"))
    .selectOption({ label: "SFTP server" });
  await dialog.getByLabel(fieldLabel("Host")).fill("nas.example.org");
  await dialog.getByLabel(control("User")).fill("backup");
  await dialog.getByLabel(control("Directory")).fill("/backups/storage-01");
  await expect(dialog.getByLabel(fieldLabel("Private key"))).toBeVisible();
  await dialog
    .getByLabel(control("Sign in with"))
    .selectOption({ label: "A password" });
  await dialog
    .getByLabel(control("Host key"))
    .fill(
      "nas.example.org ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
    );
  await dialog
    .getByLabel(fieldLabel("Password for the server"))
    .fill("nas-login");
  await dialog.getByLabel(fieldLabel("Password")).fill("nas-repository");
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(repositories).toContainText(
    "rclone:wmisftp:/backups/storage-01",
  );
  const nas = (await request("/backup-repositories")).body.find(
    (r) => r.name === "sftp-nas",
  );
  assert.deepEqual(nas.envKeys, ["SFTP_PASSWORD"]);

  // An append-only REST server with its own login.
  await page
    .getByRole("button", { name: control("Add repository") })
    .first()
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Name")).fill("rest-vault");
  await dialog
    .getByLabel(control("Kind"))
    .selectOption({ label: "REST server" });
  await dialog
    .getByLabel(control("Address"))
    .fill("https://vault.example.org:8000/storage-01");
  await dialog.getByLabel(control("Append-only server")).check();
  await expect(dialog.getByLabel(control("Deletions"))).toBeDisabled();
  await expect(dialog.getByLabel(control("Deletions"))).toHaveValue(
    "append-only",
  );
  await dialog.getByLabel(fieldLabel("User")).fill("restic");
  await dialog
    .getByLabel(fieldLabel("Password for the server"))
    .fill("vault-login");
  await dialog.getByLabel(fieldLabel("Password")).fill("vault-repository");
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(repositories).toContainText(
    "rest:https://vault.example.org:8000/storage-01/",
  );
  const vault = (await request("/backup-repositories")).body.find(
    (r) => r.name === "rest-vault",
  );
  assert.equal(vault.config.appendOnly, true);
  assert.equal(vault.immutability, "append-only");
  await expect(
    repositories.getByRole("row", { name: /rest-vault/ }),
  ).toContainText("Append-only");
  assert.deepEqual(vault.envKeys, [
    "RESTIC_REST_PASSWORD",
    "RESTIC_REST_USERNAME",
  ]);

  // Google Drive through rclone, with its token as a secret option.
  await page
    .getByRole("button", { name: control("Add repository") })
    .first()
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Name")).fill("rclone-drive");
  await dialog
    .getByLabel(control("Kind"))
    .selectOption({ label: "rclone backend" });
  await dialog.getByLabel(control("Backend")).fill("drive");
  await dialog.getByLabel(control("Path")).fill("backups/storage-01");
  await dialog.getByLabel(control("Options")).fill("scope = drive.file");
  await dialog.getByRole("button", { name: "Add variable" }).first().click();
  await dialog.getByLabel(control("Variable 1 name")).fill("token");
  await dialog
    .getByLabel(control("Variable token value"))
    .fill('{"access_token":"x"}');
  await dialog.getByLabel(fieldLabel("Password")).fill("drive-repository");
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(repositories).toContainText(
    "rclone:wmiremote:backups/storage-01",
  );
  const drive = (await request("/backup-repositories")).body.find(
    (r) => r.name === "rclone-drive",
  );
  assert.deepEqual(drive.envKeys, ["token"]);

  // Credentials from Shared configuration, and the same location refused.
  await request("/stack-values/VAULT_PASSWORD", "PUT", {
    value: "from-shared",
    secret: true,
  });
  await request("/stack-values/B2_KEY", "PUT", { value: "b2", secret: true });
  await page
    .getByRole("button", { name: control("Add repository") })
    .first()
    .click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Name")).fill("shared-b2");
  await dialog
    .getByLabel(control("Service"))
    .selectOption({ label: "Backblaze B2" });
  await dialog
    .getByLabel(control("Endpoint"))
    .fill("https://s3.us-west-004.backblazeb2.com");
  await dialog.getByLabel(control("Bucket")).fill("company-b2");
  await dialog
    .getByLabel(control("Access key ID from"))
    .selectOption({ label: "Shared value B2_KEY" });
  await dialog
    .getByLabel(control("Secret access key from"))
    .selectOption({ label: "Shared value B2_KEY" });
  await dialog
    .getByLabel(control("Password from"))
    .selectOption({ label: "Shared value VAULT_PASSWORD" });
  await expect(dialog.getByLabel(fieldLabel("Password"))).toHaveCount(0);
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(repositories).toContainText("company-b2");
  const b2 = (await request("/backup-repositories")).body.find(
    (r) => r.name === "shared-b2",
  );
  assert.equal(b2.passwordSecret, "VAULT_PASSWORD");
  assert.deepEqual(b2.sharedEnv, {
    AWS_ACCESS_KEY_ID: "B2_KEY",
    AWS_SECRET_ACCESS_KEY: "B2_KEY",
  });
  const again = await request("/backup-repositories", "POST", {
    name: "twice",
    kind: "s3",
    config: {
      provider: "b2",
      endpoint: "https://s3.us-west-004.backblazeb2.com",
      bucket: "company-b2",
    },
    passwordSecret: "VAULT_PASSWORD",
    sharedEnv: { AWS_ACCESS_KEY_ID: "B2_KEY", AWS_SECRET_ACCESS_KEY: "B2_KEY" },
  });
  assert.equal(again.status, 409);

  // Measuring a repository queues maintenance and follows it.
  await expect(
    repositories.getByRole("row", { name: /rest-vault/ }),
  ).toContainText("Not measured");
  const measureJob = "55555555-6666-4777-8888-999999999999";
  await page.route(/\/api\/backup-repositories\/[^/]+\/measure$/, (route) =>
    json(route, { id: measureJob, state: "pending" }, 202),
  );
  await page.route(new RegExp("/api/jobs/" + measureJob + "$"), (route) =>
    json(route, {
      id: measureJob,
      kind: "backup.maintenance",
      label: "Measure rest-vault",
      actor: "backup-admin",
      state: "succeeded",
      createdAt: new Date().toISOString(),
      startedAt: new Date().toISOString(),
      finishedAt: new Date().toISOString(),
      output:
        "rest-vault stores 1.2 GiB (3.4 GiB before compression) in 40 snapshots.\n",
    }),
  );
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Measure Stored Size" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Measure", exact: true }).click();
  await expect(page.getByLabel(control("Execution output"))).toContainText(
    "stores 1.2 GiB",
  );
  await page.getByRole("button", { name: control("Close dialog") }).click();

  // How long work waits for a busy repository.
  const queueForm = page.getByRole("form", { name: "Repository queue" });
  const deadline = queueForm.getByLabel(/Wait for a busy repository/);
  await expect(deadline).toHaveValue("60");
  await deadline.fill("30");
  await queueForm.getByLabel(/Sync catalogs every/).fill("12");
  await queueForm.getByRole("button", { name: control("Save") }).click();
  await expect(queueForm.getByRole("status")).toContainText("Saved");
  const queueSaved = (await request("/backup-repositories/settings")).body;
  assert.equal(queueSaved.deadlineSeconds, 1800);
  assert.equal(queueSaved.syncHours, 12);

  // Synchronizing every catalog, and one repository's.
  await page.route(/\/api\/backup-repositories\/sync$/, (route) =>
    json(
      route,
      {
        queued: ["rest-vault"],
        skipped: [{ name: "sftp-nas", reason: "No server to read it from" }],
      },
      202,
    ),
  );
  await page.getByRole("button", { name: "Sync all" }).click();
  await expect(
    page.getByText(
      "Synchronizing rest-vault. sftp-nas: No server to read it from",
    ),
  ).toBeVisible();
  assert.ok(
    (await request("/backup-repositories")).body.every((r) =>
      Array.isArray(r.queue),
    ),
  );

  // Checking integrity and restoring queue executions on the repository.
  let verified, restored, synced;
  const recoveryJob = "66666666-7777-4888-8999-aaaaaaaaaaaa";
  await page.route(
    /\/api\/backup-repositories\/[^/]+\/(verify|restore|sync)$/,
    (route) => {
      const body = route.request().postDataJSON();
      if (route.request().url().endsWith("/verify")) verified = body;
      else if (route.request().url().endsWith("/sync")) synced = body;
      else restored = body;
      return json(route, { id: recoveryJob, state: "pending" }, 202);
    },
  );
  await page.route(new RegExp("/api/jobs/" + recoveryJob + "$"), (route) =>
    json(route, {
      id: recoveryJob,
      kind: "backup.restore",
      label: "Restore latest from rest-vault",
      actor: "backup-admin",
      state: "succeeded",
      createdAt: new Date().toISOString(),
      startedAt: new Date().toISOString(),
      finishedAt: new Date().toISOString(),
      output: "Restored 12 files (4.0 KiB) into /srv/restore on storage-01.\n",
    }),
  );
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Check Integrity" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Check")).selectOption("sampled");
  await dialog.getByLabel(control("Sample (%)")).fill("25");
  await dialog.getByRole("button", { name: "Check", exact: true }).click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  assert.deepEqual(verified, {
    environmentId: storage.id,
    mode: "sampled",
    sample: 25,
  });
  await page.getByRole("button", { name: control("Close dialog") }).click();

  // Checks on a schedule of the repository's own.
  let scheduled;
  await page.route(
    /\/api\/backup-repositories\/[^/]+\/verify-schedule$/,
    (route) => {
      scheduled = route.request().postDataJSON();
      return json(route, { ok: true });
    },
  );
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Check Schedule" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Repository check: rest-vault");
  await dialog.getByLabel(control("Cron schedule")).fill("30 3 * * 6");
  await dialog.getByLabel(control("Timezone")).fill("UTC");
  await dialog.getByLabel(fieldLabel("Check")).selectOption("full");
  await dialog.getByRole("button", { name: "Save schedule" }).click();
  await expect(dialog).toHaveCount(0);
  assert.deepEqual(scheduled, {
    schedule: "30 3 * * 6",
    timezone: "UTC",
    mode: "full",
    sample: 10,
    environmentId: storage.id,
  });

  // A damaged repository shows its packs and the repair steps.
  const damagedPack =
    "12c68ecd25c5083b64c6d6b4fcdadb948a965c57bd9a789c9418b5e865fdbe67";
  await page.route(/\/api\/backup-repositories$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const response = await route.fetch();
    const body = await response.json();
    for (const r of body)
      if (r.name === "rest-vault") {
        r.verify = {
          status: "damaged",
          mode: "all data",
          message:
            "restic found errors in the repository: repository contains errors",
          packs: [damagedPack],
          server: "storage-01",
          at: new Date().toISOString(),
          guidance: [
            "restic repair packs " +
              damagedPack +
              " — salvages what can be read",
            "restic repair index — rebuilds the index",
          ],
        };
        r.verifySchedule = {
          schedule: "30 3 * * 6",
          timezone: "UTC",
          mode: "full",
          sample: 0,
          environmentId: storage.id,
          nextRun: new Date(Date.now() + 864e5).toISOString(),
        };
      }
    return json(route, body);
  });
  await page.getByRole("tab", { name: "Snapshots" }).click();
  await page.getByRole("tab", { name: "Repositories" }).click();
  const vaultRow = repositories.getByRole("row", { name: /rest-vault/ });
  await expect(vaultRow).toContainText("Damaged");
  await expect(vaultRow).toContainText("Checked on schedule 30 3 * * 6");
  await vaultRow.getByText("Damaged").click();
  await expect(vaultRow).toContainText("Affected packs: " + damagedPack);
  await expect(
    vaultRow.getByRole("list", { name: "Repair steps for rest-vault" }),
  ).toContainText("restic repair packs " + damagedPack);
  await page.unroute(/\/api\/backup-repositories$/);
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Sync Catalog" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("Nothing in the repository changes");
  await dialog.getByRole("button", { name: "Sync", exact: true }).click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  assert.equal(synced.environmentId, storage.id);
  await page.getByRole("button", { name: control("Close dialog") }).click();

  // Keys: rotate to a brought password, revoke another key, reveal.
  let rotateBody, revealBody, revokedKey;
  const keyState = {
    shared: false,
    versions: [
      {
        version: 1,
        resticKey: "aaaa1111",
        state: "active",
        createdBy: "",
        createdAt: new Date().toISOString(),
        retiredAt: null,
        message: "The password the repository was added with",
      },
    ],
    reveals: [],
    keys: [
      {
        id: "aaaa1111" + "0".repeat(56),
        user: "root",
        host: "storage-01",
        created: new Date().toISOString(),
        current: true,
      },
      {
        id: "bbbb2222" + "0".repeat(56),
        user: "ops",
        host: "laptop",
        created: new Date().toISOString(),
        current: false,
      },
    ],
  };
  await page.route(/\/api\/backup-repositories\/[^/]+\/keys(\?.*)?$/, (route) =>
    json(route, keyState),
  );
  await page.route(
    /\/api\/backup-repositories\/[^/]+\/keys\/rotate$/,
    (route) => {
      rotateBody = route.request().postDataJSON();
      keyState.versions[0].state = "retired";
      keyState.versions.unshift({
        version: 2,
        resticKey: "cccc3333",
        state: "active",
        createdBy: "admin",
        createdAt: new Date().toISOString(),
        retiredAt: null,
        message: "",
      });
      return json(route, {
        version: 2,
        added: "cccc3333",
        removed: "aaaa1111",
        keys: [],
      });
    },
  );
  await page.route(
    /\/api\/backup-repositories\/[^/]+\/keys\/[0-9a-f]+\/remove$/,
    (route) => {
      revokedKey = new URL(route.request().url()).pathname.split("/").at(-2);
      keyState.keys = keyState.keys.filter((k) => !k.id.startsWith(revokedKey));
      return json(route, { keys: keyState.keys });
    },
  );
  await page.route(
    /\/api\/backup-repositories\/[^/]+\/keys\/reveal$/,
    (route) => {
      revealBody = route.request().postDataJSON();
      keyState.reveals.unshift({
        version: 2,
        revealedBy: "admin",
        reason: revealBody.reason,
        at: new Date().toISOString(),
      });
      return json(route, {
        repository: "rest:https://vault",
        password: "brought-my-own-key-1",
        version: 2,
      });
    },
  );
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Keys" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("separate from Core's master.key");
  await dialog.getByLabel(control("New password")).fill("brought-my-own-key-1");
  await dialog.getByRole("button", { name: "Rotate key" }).click();
  await expect(dialog.getByRole("status")).toContainText("Rotated");
  assert.equal(rotateBody.newPassword, "brought-my-own-key-1");
  await expect(
    dialog.getByRole("list", { name: "Key versions" }),
  ).toContainText("Version 2 · key cccc3333 · by admin");
  await dialog.getByRole("button", { name: control("Revoke") }).click();
  await expect(
    dialog.getByRole("list", { name: "Repository keys" }),
  ).not.toContainText("laptop");
  assert.equal(revokedKey, "bbbb2222");
  await dialog
    .getByLabel(control("Reason to reveal"))
    .fill("Offline recovery drill");
  await dialog.getByRole("button", { name: control("Reveal") }).click();
  await expect(dialog.getByLabel(control("Revealed password"))).toHaveText(
    "brought-my-own-key-1",
  );
  await expect(dialog.getByRole("list", { name: "Reveals" })).toContainText(
    "admin: Offline recovery drill",
  );
  await page.getByRole("button", { name: control("Close dialog") }).click();

  // Bandwidth: a repository's limit applies to work with it.
  const bandwidth = page.getByRole("region", { name: "Bandwidth limits" });
  await bandwidth.getByLabel(control("Limit for")).selectOption("repository");
  await bandwidth
    .getByLabel(control("Which"))
    .selectOption({ label: "rest-vault" });
  await bandwidth.getByLabel(control("Upload (KiB/s)")).fill("2048");
  await bandwidth.getByRole("button", { name: "Save limit" }).click();
  await expect(
    bandwidth.getByRole("table", { name: "Limits set" }),
  ).toContainText("2048 KiB/s");
  await bandwidth.getByLabel(fieldLabel("Server")).selectOption(storage.id);
  await expect(
    bandwidth.getByRole("list", { name: "Effective limits" }),
  ).toContainText(
    "rest-vault: upload 2,048 KiB/s (repository), download unlimited",
  );
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Restore" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel(fieldLabel("Snapshot"))).toHaveValue("latest");
  await dialog
    .getByLabel(control("Directory in the snapshot"))
    .fill("/srv/app");
  await dialog.getByLabel(control("Restore into")).fill("/srv/restore");
  await dialog.getByRole("button", { name: "Restore", exact: true }).click();
  await expect(page.getByLabel(control("Execution output"))).toContainText(
    "Restored 12 files",
  );
  assert.deepEqual(restored, {
    environmentId: storage.id,
    snapshot: "latest",
    path: "/srv/app",
    target: "/srv/restore",
  });
  await page.getByRole("button", { name: control("Close dialog") }).click();

  // Importing a repository's existing history (the agent is a fixture).
  await page.route(/\/api\/backup-repositories\/[^/]+\/import$/, (route) =>
    json(route, {
      snapshots: 12,
      added: 12,
      hosts: ["legacy-01"],
      policies: [],
    }),
  );
  await page
    .getByRole("button", { name: "More actions for rest-vault" })
    .click();
  await page.getByRole("menuitem", { name: "Import History" }).click();
  dialog = page.getByRole("dialog");
  await dialog
    .getByRole("button", { name: "Import snapshots" })
    .first()
    .click();
  await expect(dialog.getByRole("status")).toContainText(
    "12 snapshots, 12 new · from legacy-01",
  );
  await dialog.getByRole("button", { name: "Close", exact: true }).click();

  // A connection test from the agent's server (the agent is a fixture), and
  // disabling a repository.
  await page.route(/\/api\/backup-repositories\/test$/, (route) => {
    const body = JSON.parse(route.request().postData());
    assert.equal(body.environmentId, storage.id);
    return json(route, {
      state: "wrong-password",
      message: "A repository is there and the password does not open it",
      server: "storage-01",
      at: new Date().toISOString(),
    });
  });
  await page.getByRole("button", { name: "Test rest-vault" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Test connection" }).click();
  await expect(dialog.getByRole("status")).toContainText("Wrong password");
  await dialog.getByRole("button", { name: "Close", exact: true }).click();
  await page.getByRole("button", { name: "Edit rclone-drive" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByRole("button", { name: "Test connection" }).click();
  await expect(dialog).toContainText("from storage-01");
  await dialog.getByLabel(/Enabled/).uncheck();
  await dialog.getByRole("button", { name: "Save repository" }).click();
  await expect(
    repositories.getByRole("row", { name: /rclone-drive/ }),
  ).toContainText("Disabled");

  // A policy with paths, every volume and a database dump.
  await page.getByRole("tab", { name: "Policies" }).click();
  await page
    .getByRole("button", { name: control("New policy") })
    .first()
    .click();
  dialog = page.getByRole("form", { name: "Backup policy" });
  await dialog.getByLabel(fieldLabel("Name")).fill("nightly");
  await expect(dialog.getByLabel(fieldLabel("Server"))).toHaveValue(storage.id);
  await dialog.getByLabel(control("Paths")).fill("/srv/app\n/missing");
  await dialog
    .getByRole("button", { name: control("Add source") })
    .first()
    .click();
  await dialog.getByLabel(control("Source name")).nth(1).fill("volumes");
  await dialog.getByLabel(control("Kind")).nth(1).selectOption("volumes");
  await dialog.getByLabel(control("Leave out")).fill("logs");
  await dialog
    .getByRole("button", { name: control("Add source") })
    .first()
    .click();
  await dialog.getByLabel(control("Source name")).nth(2).fill("database");
  await dialog.getByLabel(control("Kind")).nth(2).selectOption("command");
  await dialog.getByLabel(fieldLabel("Command")).fill("docker");
  await dialog
    .getByLabel(fieldLabel("Arguments"))
    .fill("exec\npostgres\npg_dumpall");
  await dialog.getByLabel(control("Saved as")).fill("db.sql");
  await dialog.getByLabel(control("Exclude")).fill("*.tmp");
  await dialog.getByRole("button", { name: "Check sources" }).click();
  const check = dialog.getByLabel(control("Source check"));
  await expect(check).toContainText("Protected");
  await expect(check).toContainText("Not found on this server");
  await expect(check).toContainText("Left out");
  assert.equal(previewed.environmentId, storage.id);
  assert.equal(previewed.sources.length, 3);
  await expect(
    dialog.getByRole("list", { name: "Repositories" }),
  ).toContainText("1. primary");
  await dialog.getByLabel(control("Keep last")).fill("3");
  await dialog.getByLabel(control("Keep daily")).fill("14");
  await dialog.getByLabel(control("Keep monthly")).fill("6");
  await dialog.getByLabel(/^Prune/).check();
  await dialog.getByLabel(/^Try again when the connection/).check();
  await dialog.getByLabel(control("More attempts")).fill("3");
  await dialog
    .getByLabel(control("Minutes to wait for reconnection"))
    .fill("45");
  await dialog.getByLabel(control("Cron schedule")).fill("0 3 * * *");
  await dialog.getByLabel(control("Timezone")).fill("UTC");
  await dialog.getByRole("button", { name: "Add hook" }).first().click();
  await dialog.getByLabel(control("Hook command")).fill("docker");
  await dialog.getByLabel(control("Hook arguments")).fill("pause\napp");
  await dialog.getByLabel(control("If it fails")).selectOption("continue");
  await dialog.getByRole("button", { name: "Add variable" }).first().click();
  await dialog.getByLabel(control("Variable 1 name")).fill("PGPASSWORD");
  await dialog
    .getByLabel(control("Variable PGPASSWORD value"))
    .fill("db-secret");
  await dialog.getByRole("button", { name: "Review policy" }).click();
  // The review replaces the form, which keeps its values behind it.
  await page.getByRole("button", { name: "Save policy" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(notice()).toContainText("The repository primary is empty");
  assert.deepEqual(saved.sources, [
    { name: "files", kind: "path", paths: ["/srv/app", "/missing"] },
    { name: "volumes", kind: "volumes", skip: ["logs"] },
    {
      name: "database",
      kind: "command",
      command: "docker",
      args: ["exec", "postgres", "pg_dumpall"],
      filename: "db.sql",
      timeout: 0,
    },
  ]);
  assert.deepEqual(saved.excludes, ["*.tmp"]);
  assert.deepEqual(saved.recovery, { attempts: 3, waitMinutes: 45 });
  assert.deepEqual(saved.retention, {
    last: 3,
    daily: 14,
    monthly: 6,
    prune: true,
  });
  assert.deepEqual(saved.destinations, [{ repositoryId: repo.id }]);
  assert.deepEqual(saved.env, { PGPASSWORD: "db-secret" });
  assert.equal(saved.schedule, "0 3 * * *");
  assert.equal(saved.enabled, true);
  assert.deepEqual(saved.hooks, [
    {
      name: "hook-1",
      phase: "pre",
      command: "docker",
      args: ["pause", "app"],
      timeout: 300,
      onFailure: "continue",
    },
  ]);

  const table = page.getByRole("table", { name: "Backup policies" });
  await expect(table).toContainText("nightly");
  await expect(table).toContainText("storage-01");
  await expect(table).toContainText("every volume except logs");
  await expect(table).toContainText("0 3 * * *");
  await expect(table).toContainText("partial");
  await page.getByRole("button", { name: "History of nightly" }).click();
  const runs = page.getByRole("table", { name: "Runs" });
  await expect(runs).toContainText("New volumes: db");
  await expect(runs).toContainText("primary: succeeded, 2.0 KiB added");
  await page
    .getByRole("dialog")
    .getByRole("button", { name: control("Close dialog") })
    .click();
  await page.getByRole("button", { name: "Back up nightly now" }).click();
  await expect(page.getByRole("dialog")).toContainText("Back up nightly");
  assert.ok(ran);
  await page
    .getByRole("dialog")
    .getByRole("button", { name: control("Close dialog") })
    .click();

  // Health check pings: the URL is write-only; a test ping is logged.
  let pingBody = null,
    pingTested = false;
  await page.route(
    /\/api\/backup-policies\/[^/]+\/healthcheck(\/test)?$/,
    (route) => {
      if (route.request().url().endsWith("/test")) pingTested = true;
      else pingBody = route.request().postDataJSON();
      return json(route, {
        configured: true,
        host: "hc-ping.com",
        lastEvent: pingTested ? "log" : "",
        lastPingAt: pingTested ? new Date().toISOString() : null,
        lastError: "",
      });
    },
  );
  await page.getByRole("button", { name: "More actions for nightly" }).click();
  await page.getByRole("menuitem", { name: "Health Check" }).click();
  let hcDialog = page.getByRole("dialog");
  await expect(hcDialog).toContainText(
    "Each run pings a Healthchecks.io check",
  );
  await hcDialog
    .getByLabel(control("Ping URL"))
    .fill("https://hc-ping.com/0f6a7b8c");
  await hcDialog.getByRole("button", { name: control("Save") }).click();
  assert.deepEqual(pingBody, { url: "https://hc-ping.com/0f6a7b8c" });
  await expect(hcDialog.getByLabel(control("Ping URL"))).toHaveValue("");
  await hcDialog.getByRole("button", { name: "Send test ping" }).click();
  await expect(
    hcDialog.getByLabel(control("Health check status")),
  ).toContainText("Pinging hc-ping.com · last log");
  assert.ok(pingTested);
  await hcDialog.getByRole("button", { name: control("Close dialog") }).click();

  // The snapshot catalog, filtered and a page at a time.
  const snapshotQueries = [];
  const snap = (n, extra) => ({
    id: "c0000000-0000-4000-8000-00000000000" + n,
    snapshot: n + "a1b2c3d4e5f60718293a4b5c6d7e8f90",
    repositoryId: repo.id,
    repositoryName: "primary",
    time: new Date(Date.UTC(2026, 9, 10 - n)).toISOString(),
    host: "storage-01",
    paths: ["/srv/app", "/etc/nginx"],
    tags: ["wmi:source:files"],
    bytes: 4096,
    files: 12,
    added: 1024,
    policyId: "",
    policyName: "nightly",
    source: "files",
    volume: "",
    runId: "",
    jobId: "",
    provenance: "backup",
    recordedBy: "",
    recordedAt: new Date().toISOString(),
    ...extra,
  });
  await page.route(/\/api\/backup-snapshots(\?.*)?$/, (route) => {
    const url = new URL(route.request().url());
    snapshotQueries.push(url.search);
    if (url.searchParams.get("cursor") === "page-2")
      return json(route, {
        items: [
          snap(3, {
            host: "laptop",
            provenance: "imported",
            recordedBy: "backup-admin",
            policyName: "",
            source: "",
          }),
        ],
        nextCursor: "",
        hosts: ["laptop", "storage-01"],
        detached: [],
      });
    return json(route, {
      items: [
        snap(1, {
          jobId: recoveryJob,
          lastTest: { status: "passed", at: new Date().toISOString() },
        }),
        snap(2, { host: "retired-01" }),
      ],
      nextCursor: "page-2",
      hosts: ["laptop", "storage-01"],
      detached: [
        { key: "k-old", name: "old-nas", url: "/mnt/old-nas", snapshots: 7 },
      ],
    });
  });
  await page.getByRole("tab", { name: "Snapshots" }).click();
  const catalogTable = page.getByRole("table", {
    name: "Repository snapshots",
  });
  await expect(catalogTable).toContainText("1a1b2c3d");
  await expect(catalogTable).toContainText("and 1 more");
  await expect(catalogTable).toContainText("Restores");
  await expect(catalogTable).toContainText("Not tested");
  // A restore test runs as an execution.
  let tested;
  await page.route(
    /\/api\/backup-snapshots\/[^/?]+\/restore-test$/,
    (route) => {
      tested = route.request().url();
      return json(route, { id: recoveryJob, state: "pending" }, 202);
    },
  );
  await catalogTable
    .getByRole("button", { name: "Test restoring 2a1b2c3d" })
    .click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  assert.ok(
    tested.endsWith("/c0000000-0000-4000-8000-000000000002/restore-test"),
  );
  await page.getByRole("button", { name: control("Close dialog") }).click();
  await page.getByRole("button", { name: "Load more" }).click();
  await expect(catalogTable).toContainText("Imported");
  await expect(catalogTable).toContainText("by backup-admin");
  await expect(page.getByRole("button", { name: "Load more" })).toHaveCount(0);
  const filters = page.getByRole("search", { name: "Filter snapshots" });
  await filters.getByLabel(control("Host")).selectOption("laptop");
  await filters.getByLabel(control("Origin")).selectOption("imported");
  await filters.getByLabel(control("From")).fill("2026-10-01");
  await expect.poll(() => snapshotQueries.at(-1)).toContain("from=");
  const last = new URLSearchParams(snapshotQueries.at(-1));
  assert.equal(last.get("host"), "laptop");
  assert.equal(last.get("provenance"), "imported");
  assert.ok(last.get("from").startsWith("2026-"));
  await filters.getByLabel(control("Origin")).selectOption("");
  await filters.getByLabel(control("Host")).selectOption("");
  await catalogTable
    .getByRole("button", { name: control("Backup run") })
    .click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  await page.getByRole("button", { name: control("Close dialog") }).click();
  // Removing a record needs its short ID, and leaves the repository alone.
  let removedRecord;
  await page.route(/\/api\/backup-snapshots\/[^/?]+$/, (route) => {
    removedRecord = {
      url: route.request().url(),
      method: route.request().method(),
      body: route.request().postDataJSON(),
    };
    return json(route, { ok: true });
  });
  await catalogTable
    .getByRole("button", { name: "More actions for 2a1b2c3d" })
    .click();
  await page.getByRole("menuitem", { name: "Remove Record" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText(
    "The snapshot and its data stay in primary",
  );
  const removeButton = dialog.getByRole("button", { name: "Remove record" });
  await expect(removeButton).toBeDisabled();
  await dialog.getByLabel(control("Type 2a1b2c3d to confirm")).fill("2a1b2c3d");
  await removeButton.click();
  await expect(dialog).toHaveCount(0);
  assert.equal(removedRecord.method, "DELETE");
  assert.ok(
    removedRecord.url.endsWith("/c0000000-0000-4000-8000-000000000002"),
  );
  assert.deepEqual(removedRecord.body, { confirm: "2a1b2c3d" });
  // Restoring from the catalog is planned, reviewed, then run.
  const plans = [];
  const planRuns = [];
  const planFor = (body) => ({
    id: "plan-" + (plans.length + 1),
    snapshot: "1a1b2c3d4e5f60718293a4b5c6d7e8f90",
    repository: "primary",
    server: "storage-01",
    origin: body.environmentId !== "other",
    destination: body.destination,
    target: body.target,
    paths: body.paths.length ? body.paths : ["/srv/app"],
    overwrite: body.overwrite,
    digest: "digest-" + (plans.length + 1),
    sources:
      body.destination === "original"
        ? [
            { path: "/srv/app", status: "planned" },
            {
              path: "/var/lib/docker/volumes/db/_data",
              status: "skipped",
              reason:
                "In use by running containers: postgres. Stop them, restore, then start them again",
            },
          ]
        : [{ path: "/srv/restore", status: "planned" }],
    confirm: body.destination === "original" ? "1a1b2c3d" : "",
    plan: {
      restored: 3,
      updated: body.destination === "original" ? 1 : 0,
      unchanged: 7,
      bytes: 4096,
      truncated: false,
      items: [
        { action: "restored", path: "/srv/app/new.txt", size: 1024 },
        ...(body.destination === "original"
          ? [{ action: "updated", path: "/srv/app/config.yml", size: 2048 }]
          : []),
      ],
    },
  });
  await page.route(/\/api\/backup-restores\/plan$/, (route) => {
    const body = route.request().postDataJSON();
    const plan = planFor(body);
    plans.push(body);
    return json(route, plan);
  });
  await page.route(/\/api\/backup-restores\/[^/]+\/run$/, (route) => {
    planRuns.push({
      url: route.request().url(),
      body: route.request().postDataJSON(),
    });
    return json(route, { id: recoveryJob, state: "pending" }, 202);
  });
  await catalogTable
    .getByRole("button", { name: "More actions for 1a1b2c3d" })
    .click();
  await page.getByRole("menuitem", { name: "Restore" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Back to the original location")).check();
  await dialog.getByLabel(control("Existing files")).selectOption("if-newer");
  await dialog.getByRole("button", { name: "Review restore" }).click();
  assert.deepEqual(plans[0], {
    snapshotId: "c0000000-0000-4000-8000-000000000001",
    paths: [],
    destination: "original",
    target: "",
    overwrite: "if-newer",
    environmentId: "",
    confirmServer: "",
  });
  await expect(
    dialog.getByRole("region", { name: "Restore plan" }),
  ).toContainText("1Overwritten");
  await expect(
    dialog.getByRole("table", { name: "Planned changes" }),
  ).toContainText("/srv/app/config.yml");
  await expect(dialog).toContainText("That Server made this snapshot.");
  await expect(dialog.getByRole("note")).toContainText(
    "1 of 2 paths will be skipped",
  );
  await expect(
    dialog.getByRole("table", { name: "Planned paths" }),
  ).toContainText("In use by running containers: postgres");
  const restoreButton = dialog.getByRole("button", {
    name: "Restore",
    exact: true,
  });
  await expect(restoreButton).toBeDisabled();
  await dialog
    .getByLabel(control("Type 1a1b2c3d to restore over the original location"))
    .fill("1a1b2c3d");
  await restoreButton.click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  assert.ok(planRuns[0].url.endsWith("/api/backup-restores/plan-1/run"));
  assert.deepEqual(planRuns[0].body, {
    digest: "digest-1",
    confirm: "1a1b2c3d",
  });
  await page.getByRole("button", { name: control("Close dialog") }).click();
  // Selected paths into a directory, through a replacement server.
  await catalogTable
    .getByRole("button", { name: "More actions for 2a1b2c3d" })
    .click();
  await page.getByRole("menuitem", { name: "Restore" }).click();
  dialog = page.getByRole("dialog");
  await dialog.getByLabel(control("Selected files and directories")).check();
  await dialog
    .getByLabel(control("Paths in the snapshot"))
    .fill("/srv/app/config.yml\n/etc/nginx");
  await dialog
    .getByLabel(control("Directory on the Server"))
    .fill("/srv/restore");
  await dialog.getByRole("button", { name: "Review restore" }).click();
  assert.deepEqual(plans[1].paths, ["/srv/app/config.yml", "/etc/nginx"]);
  assert.equal(plans[1].target, "/srv/restore");
  await expect(dialog.getByLabel(/Type .* to restore/)).toHaveCount(0);
  await dialog.getByRole("button", { name: "Restore", exact: true }).click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  assert.deepEqual(planRuns[1].body, { digest: "digest-2", confirm: "" });
  await page.getByRole("button", { name: control("Close dialog") }).click();
  // Browsing a snapshot's directories, then restoring one of them.
  const browsed = [];
  const listings = {
    "/": [{ name: "srv", type: "dir", path: "/srv" }],
    "/srv": [{ name: "app", type: "dir", path: "/srv/app" }],
    "/srv/app": [
      {
        name: "config.yml",
        type: "file",
        path: "/srv/app/config.yml",
        size: 2048,
        mode: "-rw-r--r--",
        modTime: new Date().toISOString(),
        uid: 0,
        gid: 0,
        user: "root",
        group: "root",
      },
      {
        name: "current",
        type: "symlink",
        path: "/srv/app/current",
        size: 0,
        mode: "Lrwxrwxrwx",
        modTime: new Date().toISOString(),
        uid: 0,
        gid: 0,
        link: "releases/42",
      },
    ],
  };
  await page.route(/\/api\/backup-snapshots\/[^/?]+\/browse\?/, (route) => {
    const url = new URL(route.request().url());
    browsed.push(url.search);
    const dir = url.searchParams.get("path");
    const viaOther = url.searchParams.get("environmentId") === "other";
    return json(route, {
      id: "1a1b2c3d4e5f60718293a4b5c6d7e8f90",
      path: dir,
      server: "storage-01",
      environmentId: storage.id,
      origin: !viaOther,
      host: "storage-01",
      truncated: false,
      paths: ["/srv/app"],
      time: new Date().toISOString(),
      entries: (listings[dir] || []).map((e) => ({
        size: 0,
        mode: "drwxr-xr-x",
        modTime: new Date().toISOString(),
        uid: 0,
        gid: 0,
        ...e,
      })),
    });
  });
  await catalogTable.getByRole("button", { name: "Browse 1a1b2c3d" }).click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("note")).toContainText(
    "Read through storage-01, which made this snapshot.",
  );
  const contents = dialog.getByRole("table", { name: "Snapshot contents" });
  await contents.getByRole("button", { name: "srv", exact: true }).click();
  await contents.getByRole("button", { name: "app", exact: true }).click();
  await expect(contents).toContainText("config.yml");
  await expect(contents).toContainText("2.0 KiB");
  await expect(contents).toContainText("root:root");
  await expect(contents).toContainText("→ releases/42");
  await expect(
    dialog.getByRole("navigation", { name: "Snapshot path" }),
  ).toContainText("srv");
  assert.equal(new URLSearchParams(browsed.at(-1)).get("path"), "/srv/app");
  // Downloads go through single-use tickets.
  const tickets = [];
  await page.route(/\/api\/backup-snapshots\/[^/?]+\/download$/, (route) => {
    const body = route.request().postDataJSON();
    tickets.push(body);
    const name = body.archive ? "app.zip" : "config.yml";
    return json(route, {
      url: "/api/backup-downloads/ticket-" + tickets.length,
      expiresAt: new Date(Date.now() + 60000).toISOString(),
      server: "storage-01",
      filename: name,
    });
  });
  await page.route(/\/api\/backup-downloads\/ticket-\d+$/, (route) =>
    route.fulfill({
      status: 200,
      contentType: "application/octet-stream",
      headers: { "Content-Disposition": "attachment; filename=config.yml" },
      body: "setting: 1",
    }),
  );
  const fileDownload = page.waitForEvent("download");
  await contents.getByRole("button", { name: "Download config.yml" }).click();
  assert.equal((await fileDownload).suggestedFilename(), "config.yml");
  assert.deepEqual(tickets[0], {
    path: "/srv/app/config.yml",
    archive: false,
    environmentId: "",
    confirmServer: "",
  });
  const zipDownload = page.waitForEvent("download");
  await dialog.getByRole("button", { name: "Download as ZIP" }).click();
  await zipDownload;
  assert.deepEqual(tickets[1], {
    path: "/srv/app",
    archive: true,
    environmentId: "",
    confirmServer: "",
  });
  await dialog.getByRole("button", { name: "Restore this directory" }).click();
  dialog = page.getByRole("dialog");
  await expect(
    dialog.getByLabel(control("Selected files and directories")),
  ).toBeChecked();
  await expect(dialog.getByLabel(control("Paths in the snapshot"))).toHaveValue(
    "/srv/app",
  );
  await dialog.getByRole("button", { name: control("Cancel") }).click();

  // A deleted repository record keeps its history: add it again with its credentials.
  await expect(
    page.getByRole("note").filter({ hasText: "old-nas" }),
  ).toContainText("Its 7 snapshots are kept here");
  await page.getByRole("button", { name: "Add old-nas again" }).first().click();
  dialog = page.getByRole("dialog");
  await expect(dialog.getByLabel(control("Location"))).toHaveValue(
    "/mnt/old-nas",
  );
  await dialog
    .getByLabel(control("Repository password"))
    .fill("old-nas-password");
  await dialog.getByRole("button", { name: "Add again" }).first().click();
  await expect(notice().filter({ hasText: "old-nas is back" })).toContainText(
    "0 snapshots are attached to it again",
  );
  assert.ok(
    (await request("/backup-repositories")).body.some(
      (r) => r.name === "old-nas" && r.url === "/mnt/old-nas",
    ),
  );

  // Coverage: which servers, volumes and containers are protected.
  const coverageQueries = [];
  await page.route(/\/api\/backup-coverage\?/, (route) => {
    coverageQueries.push(new URL(route.request().url()).search);
    return json(route, {
      staleHours: 48,
      verifyDays: 30,
      totals: {
        protected: 1,
        unverified: 1,
        unprotected: 1,
        stale: 0,
        stateless: 1,
      },
      servers: [
        {
          id: storage.id,
          name: "storage-01",
          resources: [
            {
              kind: "host",
              name: "storage-01",
              detail: "Files backed up from the server",
              status: "unverified",
              reason: "No passed restore test in 30 days",
              policies: ["nightly"],
              lastCopy: new Date().toISOString(),
              lastVerified: null,
            },
            {
              kind: "volume",
              name: "db",
              detail: "/var/lib/docker/volumes/db/_data",
              status: "protected",
              reason: "",
              policies: ["database"],
              lastCopy: new Date().toISOString(),
              lastVerified: new Date().toISOString(),
            },
            {
              kind: "container",
              name: "redis",
              detail: "redis",
              status: "unprotected",
              reason: "Not backed up: /data",
              policies: [],
              lastCopy: null,
              lastVerified: null,
            },
            {
              kind: "container",
              name: "worker",
              detail: "busybox",
              status: "stateless",
              reason: "No volumes or bind mounts to back up",
              policies: [],
              lastCopy: null,
              lastVerified: null,
            },
          ],
        },
      ],
    });
  });
  await page.getByRole("tab", { name: "Coverage" }).click();
  const coverageTable = page.getByRole("table", {
    name: "Resources of storage-01",
  });
  await expect(coverageTable).toContainText("Unprotected");
  await expect(coverageTable).toContainText("Not backed up: /data");
  await expect(coverageTable.getByRole("row", { name: /db/ })).toContainText(
    "Protected",
  );
  await page.getByLabel(control("Only what needs attention")).check();
  await expect(coverageTable.getByRole("row", { name: /worker/ })).toHaveCount(
    0,
  );
  await expect(coverageTable.getByRole("row", { name: /redis/ })).toHaveCount(
    1,
  );
  await page.getByLabel(control("Stale after (hours)")).fill("24");
  await expect.poll(() => coverageQueries.at(-1)).toContain("staleHours=24");
  // The backup gate updates pass first.
  const gateForm = page.getByRole("form", { name: "Update gate" });
  await gateForm.getByLabel(control("Gate")).selectOption("block");
  await gateForm.getByLabel(control("Repositories with a copy")).fill("2");
  await gateForm.getByRole("button", { name: "Save gate" }).click();
  await expect(gateForm.getByRole("status")).toContainText("Saved");
  const gateSaved = (await request("/backup-gate")).body;
  assert.equal(gateSaved.mode, "block");
  assert.equal(gateSaved.copies, 2);

  // The overview: totals, trend, attention and recent runs, with drill-downs.
  const day = (n) =>
    new Date(Date.now() - n * 864e5).toISOString().slice(0, 10);
  // Each destination is its own copy: one is fresh, one has nothing yet.
  await page.route(/\/api\/backup-recovery-points$/, (route) =>
    json(route, {
      generatedAt: new Date().toISOString(),
      policies: [
        {
          id: "33333333-4444-4555-8666-777777777777",
          name: "nightly",
          server: "storage-01",
          enabled: true,
          schedule: "0 2 * * *",
          nextRun: new Date(Date.now() + 36e5).toISOString(),
          lastStatus: "partial",
          lastRunAt: new Date(Date.now() - 36e5).toISOString(),
          runs: ["succeeded", "succeeded", "failed", "partial"].map(
            (status, i) => ({
              status,
              startedAt: new Date(Date.now() - (4 - i) * 864e5).toISOString(),
            }),
          ),
          copies: [
            {
              repositoryId: "a",
              repository: "local",
              kind: "local",
              latest: new Date(Date.now() - 36e5).toISOString(),
              snapshots: 4,
              verifyStatus: "ok",
              verifiedAt: new Date(Date.now() - 864e5).toISOString(),
            },
            {
              repositoryId: "b",
              repository: "offsite",
              kind: "s3",
              snapshots: 0,
            },
          ],
        },
      ],
    }),
  );
  await page.route(/\/api\/backup-dashboard$/, (route) =>
    json(route, {
      policies: 3,
      enabledPolicies: 2,
      servers: 1,
      repositories: 2,
      snapshots: 48,
      storedBytes: 5 * 1024 * 1024 * 1024,
      measured: 1,
      trend: Array.from({ length: 30 }, (_, i) => ({
        day: day(29 - i),
        succeeded: i % 3 ? 2 : 1,
        partial: i === 20 ? 1 : 0,
        failed: i === 29 ? 1 : 0,
        bytesAdded: (i + 1) * 1024 * 1024,
      })),
      recent: [
        {
          id: "r1",
          policyId: "33333333-4444-4555-8666-777777777777",
          policyName: "nightly",
          server: "storage-01",
          trigger: "schedule",
          status: "failed",
          error: "Nothing to back up: every source was skipped",
          startedAt: new Date().toISOString(),
          finishedAt: new Date().toISOString(),
          jobId: recoveryJob,
          bytesAdded: 0,
        },
      ],
      attention: [
        {
          policyId: "33333333-4444-4555-8666-777777777777",
          policyName: "nightly",
          server: "storage-01",
          reason: "Last run failed: Nothing to back up",
          lastRun: new Date().toISOString(),
        },
      ],
    }),
  );
  await page.route(/\/api\/backup-restore-tests\?limit=5$/, (route) =>
    json(route, [
      {
        id: "t1",
        snapshot: "1a1b2c3d4e5f60718293a4b5c6d7e8f90",
        repository: "primary",
        policy: "nightly",
        server: "storage-01",
        jobId: recoveryJob,
        status: "passed",
        verified: 12,
        verifiedBytes: 4096,
        error: "",
        startedAt: new Date().toISOString(),
        checks: [{ name: "db-import", status: "passed" }],
        evidence: { totalSeconds: 42.5, manifestDigest: "ab".repeat(32) },
      },
    ]),
  );
  await page.getByRole("tab", { name: "Overview" }).click();
  // Proxmox Backup Server is built in again; saved servers wait to be
  // carried over to its page.
  const handOver = page.getByRole("complementary", {
    name: "Proxmox Backup Server",
  });
  await expect(handOver).toContainText(
    "2 servers wait to be carried over; nothing was deleted.",
  );
  await expect(
    handOver.getByRole("link", { name: "Open Proxmox Backup Server" }),
  ).toHaveAttribute("href", "#Proxmox Backup Server");
  const restoreTests = page.getByRole("region", { name: "Restore tests" });
  await expect(restoreTests).toContainText("12 files (4.0 KiB) read back");
  await expect(restoreTests).toContainText(
    "recovered in 42.5s, 1 of 1 checks passed",
  );
  await expect(
    restoreTests.getByRole("link", { name: "Evidence" }),
  ).toHaveAttribute("href", "/api/backup-restore-tests/t1/evidence");
  // The verdict: a failing policy outranks everything else.
  const health = page.locator(".bk-health");
  await expect(health).toContainText("1 policy is failing");
  await expect(health).toContainText("2 of 3 policies enabled");
  const totals = page.getByLabel(control("Backup totals"));
  await expect(totals).toContainText("1 of 2");
  await expect(totals).toContainText("Restore Tested");
  await expect(
    page.getByRole("region", { name: "Repositories" }),
  ).toContainText("5.0 GiB stored, 1 of 2 measured");
  const points = page.getByRole("region", { name: "Policies" });
  await expect(points).toContainText("Fresh");
  await expect(points).toContainText("No recovery point yet");
  await expect(points).toContainText("Integrity never checked");
  // Run history: four runs, summarised in words, each mark named.
  await expect(points).toContainText("2 succeeded · 1 partial · 1 failed");
  await expect(
    points.getByRole("list", { name: "nightly: last 4 runs, oldest first" }),
  ).toBeVisible();
  await expect(
    page.getByRole("region", { name: "Needs Attention" }),
  ).toContainText("Last run failed: Nothing to back up");
  await expect(
    page.getByRole("region", { name: "Last 30 days" }),
  ).toContainText("1 partial · 1 failed");
  await expect(page.getByRole("img", { name: /Runs per day/ })).toBeVisible();
  const recentRuns = page.getByRole("table", { name: "Recent backup runs" });
  await recentRuns.getByRole("button", { name: control("Output") }).click();
  await expect(page.getByLabel(control("Execution output"))).toBeVisible();
  await page.getByRole("button", { name: control("Close dialog") }).click();
  snapshotQueries.length = 0;
  await recentRuns.getByRole("button", { name: "nightly" }).click();
  await expect(page.getByRole("tab", { name: "Snapshots" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
  await expect
    .poll(() => snapshotQueries.at(-1))
    .toContain("policy=33333333-4444-4555-8666-777777777777");
  await expect(
    page
      .getByRole("search", { name: "Filter snapshots" })
      .getByLabel(control("Policy")),
  ).toHaveValue("");

  // A server's uptime and restart needs, from its agent, in Hosts.
  await page.route(/\/api\/environments\/[^/]+\/host$/, (route) =>
    json(route, {
      hostname: "storage-01",
      operatingSystem: "Ubuntu 24.04.1 LTS",
      osType: "linux",
      kernel: "6.8.0-45-generic",
      architecture: "x86_64",
      cpus: 4,
      memory: 8 * 1024 ** 3,
      engine: "Docker Engine",
      engineVersion: "27.3.1",
      apiVersion: "1.47",
      storageDriver: "overlay2",
      driverStatus: [],
      loggingDriver: "json-file",
      cgroupDriver: "systemd",
      cgroupVersion: "2",
      rootDir: "/var/lib/docker",
      defaultRuntime: "runc",
      runtimes: [],
      securityOptions: [],
      containers: 3,
      images: 5,
      plugins: {
        volume: [],
        network: [],
        log: [],
        authorization: [],
        managed: [],
      },
      management: { enabled: true, available: true, reason: "" },
      status: {
        uptimeSeconds: 3 * 86400 + 4 * 3600 + 5 * 60,
        bootTime: "2026-10-08T07:55:00Z",
        runningKernel: "6.8.0-45-generic",
        rebootRequired: true,
        rebootReasons: ["The system asks for a restart (/run/reboot-required)"],
        rebootPackages: ["linux-image-6.8.0-47-generic"],
      },
    }),
  );
  await page.route(
    /\/api\/environments\/[^/]+\/host\/(files|devices|disks)/,
    (route) => json(route, { path: "/", truncated: false, entries: [] }),
  );
  await openArea(page, "Infrastructure");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Hosts", exact: true })
    .click();
  await page.getByLabel(control("Environment")).selectOption(storage.id);
  await expect(
    page.getByRole("region", { name: "Host details" }),
  ).toContainText("3d 4h 5m");
  await expect(
    page.getByRole("region", { name: "Host details" }),
  ).toContainText("Needed");
  await expect(
    page.getByRole("note", { name: "Restart needed" }),
  ).toContainText(/Waiting on 1 package.*linux-image-6\.8\.0-47-generic/);
  // Pending package updates, with how old the package lists are.
  let updatesChecked = false;
  await page.route(
    /\/api\/environments\/[^/]+\/host\/updates(\/check)?$/,
    (route) => {
      if (route.request().method() === "GET" && !updatesChecked)
        return json(route, { error: "Not checked yet" }, 404);
      updatesChecked = true;
      return json(route, {
        distribution: "Ubuntu 24.04.1 LTS",
        manager: "apt",
        updates: [
          {
            name: "libssl3",
            current: "3.0.13-0ubuntu3.1",
            available: "3.0.13-0ubuntu3.4",
            repository: "noble-updates,noble-security",
            security: true,
          },
          {
            name: "curl",
            current: "8.5.0-2ubuntu10.4",
            available: "8.5.0-2ubuntu10.5",
            repository: "noble-updates",
            security: false,
          },
        ],
        security: 1,
        rebootRequired: true,
        rebootReasons: [],
        metadataAt: new Date(Date.now() - 10 * 86400000).toISOString(),
        checkedAt: new Date().toISOString(),
        command: "chroot / apt list --upgradable",
        evidence:
          "Listing...\nlibssl3/noble-updates,noble-security 3.0.13-0ubuntu3.4 amd64 [upgradable from: 3.0.13-0ubuntu3.1]\n",
      });
    },
  );
  // Reviewed package updates: plans, windows and runs.
  const pkgJob = "44444444-5555-4666-8777-888888888888";
  const nextWindow = new Date(Date.now() + 3 * 3600000).toISOString();
  const hostPlans = [];
  let planBody, runBody;
  await page.route(
    /\/api\/environments\/[^/]+\/host\/update-plans$/,
    (route) => {
      if (route.request().method() === "POST") {
        planBody = route.request().postDataJSON();
        hostPlans.unshift({
          id: "plan-1",
          packages: [
            {
              name: "libssl3",
              current: "3.0.13-0ubuntu3.1",
              available: "3.0.13-0ubuntu3.4",
              security: true,
            },
          ],
          reboot: planBody.reboot,
          procedureId: planBody.procedureId,
          commands: [
            "apt-get update",
            "apt-get install -y --only-upgrade libssl3",
            "systemctl --no-block reboot",
          ],
          digest: "d1",
          createdBy: "admin",
          createdAt: new Date().toISOString(),
          stale: false,
          runs: [],
        });
        return json(route, hostPlans[0]);
      }
      return json(route, hostPlans);
    },
  );
  await page.route(/\/api\/host-updates\/settings$/, (route) =>
    json(route, {
      windows: [
        {
          name: "Nightly",
          days: [1, 2, 3, 4, 5],
          start: "02:00",
          end: "04:00",
          timezone: "UTC",
        },
      ],
      requireWindow: true,
      rebootMinutes: 15,
      version: 2,
      open: false,
      nextWindow,
    }),
  );
  await page.route(/\/api\/procedures$/, (route) =>
    json(route, [{ id: "proc-1", name: "Verify web" }]),
  );
  await page.route(/\/api\/host-update-plans\/plan-1\/run$/, (route) => {
    runBody = route.request().postDataJSON();
    hostPlans[0].runs.unshift({
      id: "run-1",
      status: "succeeded",
      jobId: pkgJob,
      requestedBy: "admin",
      override: runBody.override,
      scheduledFor: null,
      finishedAt: new Date().toISOString(),
      message: "Upgraded and verified",
      createdAt: new Date().toISOString(),
      evidence: {
        gate: "passed",
        upgraded: ["libssl3"],
        remaining: [],
        rebootRequired: true,
        rebooted: true,
        bootBefore: new Date(Date.now() - 86400000).toISOString(),
        bootAfter: new Date().toISOString(),
        rebootRequiredAfter: false,
        procedureState: "succeeded",
        verified: true,
      },
    });
    return json(route, { id: pkgJob, state: "queued" }, 202);
  });
  await page.route(new RegExp("/api/jobs/" + pkgJob + "$"), (route) =>
    json(route, {
      id: pkgJob,
      kind: "host.packages",
      resource: "host:x",
      label: "Package updates · storage-01",
      actor: "admin",
      state: "succeeded",
      createdAt: new Date().toISOString(),
      output:
        "Upgrading 1 package(s): libssl3.\nVerified: the packages are upgraded, the server restarted and the Procedure succeeded.\n",
    }),
  );
  const updatesPanel = page.getByRole("region", { name: "Package updates" });
  await expect(updatesPanel).toContainText("Not checked yet");
  await updatesPanel.getByRole("button", { name: "Check for updates" }).click();
  await expect(updatesPanel).toContainText(
    "2 updates pending, 1 for security. A restart is needed.",
  );
  await expect(
    updatesPanel.getByRole("table", { name: "Pending updates" }),
  ).toContainText("3.0.13-0ubuntu3.1 → 3.0.13-0ubuntu3.4");
  await expect(
    updatesPanel.getByRole("note", { name: "Package lists age" }),
  ).toContainText("10 days ago. Refresh them on the Server (apt update)");
  await updatesPanel.getByText("Evidence").click();
  await expect(
    updatesPanel.getByLabel(control("Update check evidence")),
  ).toContainText("$ chroot / apt list --upgradable");
  const plansGroup = updatesPanel.getByRole("group", {
    name: "Reviewed package updates",
  });
  await expect(plansGroup).toContainText("All 2 pending packages.");
  await plansGroup.getByRole("checkbox", { name: "libssl3" }).check();
  await plansGroup.getByLabel(fieldLabel("Restart")).selectOption("always");
  await plansGroup
    .getByLabel(control("Verify with a Procedure"))
    .selectOption("proc-1");
  await plansGroup
    .getByRole("button", { name: control("Review plan") })
    .click();
  await expect(plansGroup.getByLabel(control("Plan commands"))).toContainText(
    "$ apt-get install -y --only-upgrade libssl3",
  );
  assert.deepEqual(planBody, {
    packages: ["libssl3"],
    reboot: "always",
    procedureId: "proc-1",
  });
  await expect(
    plansGroup.getByRole("button", { name: /Run in the Next Window/ }),
  ).toBeVisible();
  await plansGroup
    .getByLabel(control("Reason to run outside the windows"))
    .fill("urgent OpenSSL fix");
  await plansGroup.getByRole("button", { name: control("Run now") }).click();
  await expect(page.getByRole("dialog")).toContainText(
    "Verified: the packages are upgraded",
  );
  await page.getByRole("button", { name: control("Close dialog") }).click();
  assert.deepEqual(runBody, {
    digest: "d1",
    when: "now",
    override: "urgent OpenSSL fix",
  });
  const pkgRuns = plansGroup.getByRole("list", { name: "Package update runs" });
  await expect(pkgRuns).toContainText("succeeded");
  await expect(pkgRuns).toContainText("restarted");
  await expect(pkgRuns).toContainText("Procedure succeeded · verified");
  await expect(pkgRuns).toContainText(
    "outside the windows: urgent OpenSSL fix",
  );
  await expect(
    plansGroup.getByText(/Maintenance windows · next/i),
  ).toBeVisible();

  // Proxmox clusters: added with a scoped token, then discovered.
  const clusters = [];
  let addedCluster,
    discovered = false;
  const pveInventory = {
    discoveredAt: new Date().toISOString(),
    nodes: [
      {
        name: "pve1",
        status: "online",
        cpu: 0.12,
        maxCpu: 16,
        mem: 8 * 1024 ** 3,
        maxMem: 64 * 1024 ** 3,
        uptime: 86400,
      },
    ],
    guests: [
      {
        vmid: 100,
        name: "web",
        type: "qemu",
        node: "pve1",
        status: "running",
        template: false,
        cpu: 0.3,
        maxCpu: 4,
        mem: 2 * 1024 ** 3,
        maxMem: 4 * 1024 ** 3,
        disk: 0,
        maxDisk: 32 * 1024 ** 3,
        uptime: 7200,
        tags: ["prod"],
        configOk: true,
        volumes: [
          {
            key: "scsi0",
            storage: "local-lvm",
            volume: "vm-100-disk-0",
            size: "32G",
          },
        ],
      },
      {
        vmid: 101,
        name: "db",
        type: "lxc",
        node: "pve1",
        status: "stopped",
        template: false,
        cpu: 0,
        maxCpu: 2,
        mem: 0,
        maxMem: 1024 ** 3,
        disk: 0,
        maxDisk: 8 * 1024 ** 3,
        uptime: 0,
        tags: [],
        configOk: false,
        volumes: [],
      },
    ],
    storage: [
      {
        name: "pbs",
        node: "pve1",
        type: "pbs",
        content: "backup",
        status: "available",
        shared: true,
        used: 0,
        total: 0,
        guests: [],
      },
      {
        name: "local-lvm",
        node: "pve1",
        type: "lvmthin",
        content: "images,rootdir",
        status: "available",
        shared: false,
        used: 40 * 1024 ** 3,
        total: 400 * 1024 ** 3,
        guests: [100],
      },
    ],
  };
  await page.route(/\/api\/proxmox(\/.*)?$/, (route) => {
    const req = route.request();
    const p = new URL(req.url()).pathname;
    if (p === "/api/proxmox" && req.method() === "GET")
      return json(route, clusters);
    if (p === "/api/proxmox" && req.method() === "POST") {
      addedCluster = req.postDataJSON();
      clusters.push({
        id: "pve-1",
        name: addedCluster.name,
        url: addedCluster.url,
        tokenId: addedCluster.tokenId,
        fingerprint: addedCluster.fingerprint,
        version: 1,
        discoveredAt: null,
        error: "",
        nodes: 0,
        guests: 0,
      });
      return json(route, { id: "pve-1", version: 1 });
    }
    if (p.endsWith("/inventory"))
      return discovered
        ? json(route, pveInventory)
        : json(route, { error: "Discover the cluster first" }, 404);
    if (p.endsWith("/discover")) {
      discovered = true;
      return json(route, pveInventory);
    }
    if (p.endsWith("/status"))
      return json(route, {
        status: null,
        error: "",
        failures: 0,
        polledAt: null,
        servers: { 100: { id: "env-web", name: "web-01" } },
        busy: {},
      });
    if (p.endsWith("/guests/100"))
      return json(route, {
        guest: pveInventory.guests[0],
        status: "running",
        qmpStatus: "running",
        lock: "",
        haState: "",
        uptime: 7200,
        ips: ["10.0.10.21"],
        snapshots: [],
        current: "",
        server: { id: "env-web", name: "web-01" },
        operations: [],
        errors: [],
      });
    if (p.endsWith("/operations")) return json(route, []);
    return route.fallback();
  });
  // Guest backups: vzdump, verification and restores.
  const pveArchives = [
    {
      volid: "pbs:backup/vm/100/2026-10-11T02:00:00Z",
      storage: "pbs",
      node: "pve1",
      vmid: 100,
      format: "pbs-vm",
      size: 3 * 1024 ** 3,
      createdAt: new Date().toISOString(),
      notes: "web by WeManageIt",
      protected: false,
      verification: "",
      verifiedAt: null,
      verifiedBy: "",
    },
  ];
  const pveRecords = [];
  let backupBody, verifyBody, pveRestoreBody;
  await page.route(
    /\/api\/proxmox\/pve-1\/backups(\/(verify|restore))?$/,
    (route) => {
      const req = route.request();
      const p = new URL(req.url()).pathname;
      if (req.method() === "GET")
        return json(route, {
          archives: pveArchives,
          records: pveRecords,
          errors: [],
        });
      if (p.endsWith("/verify")) {
        verifyBody = req.postDataJSON();
        pveArchives[0].verifiedAt = new Date().toISOString();
        pveArchives[0].verifiedBy = "admin";
      } else if (p.endsWith("/restore")) pveRestoreBody = req.postDataJSON();
      else {
        backupBody = req.postDataJSON();
        pveRecords.unshift({
          id: "pb-1",
          kind: "backup",
          vmid: 100,
          volid: pveArchives[0].volid,
          targetVmid: 0,
          status: "succeeded",
          consistency:
            "application-consistent: the QEMU guest agent froze the file systems",
          jobId: "",
          requestedBy: "admin",
          createdAt: new Date().toISOString(),
        });
      }
      return json(route, { id: "", state: "queued" }, 202);
    },
  );

  // Guest updates: planned, approved, run with a recovery report.
  const guestPlans = [];
  let guestPlanBody, guestDecision, guestRunBody;
  await page.route(/\/api\/proxmox\/pve-1\/update-plans$/, (route) => {
    if (route.request().method() === "POST") {
      guestPlanBody = route.request().postDataJSON();
      guestPlans.unshift({
        id: "gp-1",
        vmid: guestPlanBody.vmid,
        guest: "web",
        type: "qemu",
        method: guestPlanBody.method,
        reboot: guestPlanBody.reboot,
        commands: [
          "Snapshot pve1/100 (qemu) as wmi-update-<time>",
          "Guest agent: env DEBIAN_FRONTEND=noninteractive apt-get -y upgrade",
          "On failure: roll back to the snapshot and start the guest",
        ],
        digest: "gd",
        createdBy: "admin",
        createdAt: new Date().toISOString(),
        approval: "pending",
        approvedBy: "",
        note: "",
        runs: [],
      });
      return json(route, guestPlans[0]);
    }
    return json(route, guestPlans);
  });
  await page.route(/\/api\/proxmox-updates\/settings$/, (route) =>
    json(route, {
      secondApprover: true,
      windows: [],
      requireWindow: false,
      healthSeconds: 120,
      rebootMinutes: 10,
      version: 1,
      open: false,
      nextWindow: null,
    }),
  );
  await page.route(/\/api\/proxmox-update-plans\/gp-1\/decision$/, (route) => {
    guestDecision = route.request().postDataJSON();
    Object.assign(guestPlans[0], {
      approval: "approved",
      approvedBy: "second-admin",
    });
    return json(route, { approval: "approved" });
  });
  await page.route(/\/api\/proxmox-update-plans\/gp-1\/run$/, (route) => {
    guestRunBody = route.request().postDataJSON();
    guestPlans[0].runs.unshift({
      id: "gr-1",
      status: "rolled-back",
      jobId: "",
      requestedBy: "admin",
      override: "",
      createdAt: new Date().toISOString(),
      report: {
        approval: "approved by second-admin",
        gate: "",
        snapshot: "wmi-update-20261011020000",
        upgraded: true,
        rebooted: false,
        health: ["https://web.example.org/health answers 500"],
        healthy: false,
        rolledBack: true,
        recovered: true,
        message:
          "Not healthy after the update. Rolled back to wmi-update-20261011020000",
        seconds: 95,
      },
    });
    return json(route, { id: "", state: "queued" }, 202);
  });
  await openArea(page, "Infrastructure");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Proxmox", exact: true })
    .click();
  await expect(page.getByText("No Proxmox clusters yet")).toBeVisible();
  await page.getByRole("button", { name: "Add cluster" }).first().click();
  dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("PVEAuditor");
  await dialog.getByLabel(control("Name")).fill("lab");
  await dialog
    .getByLabel(control("Address"))
    .fill("https://pve.example.org:8006");
  await dialog.getByLabel(control("Token ID")).fill("wemanageit@pve!discovery");
  await dialog.getByLabel(control("Token secret")).fill("token-secret-value");
  await dialog.getByRole("button", { name: control("Save") }).click();
  await expect(dialog).toHaveCount(0);
  assert.equal(addedCluster.tokenId, "wemanageit@pve!discovery");
  assert.equal(addedCluster.tokenSecret, "token-secret-value");
  await expect(page.getByText("Not read yet")).toBeVisible();
  await page.getByRole("button", { name: control("Refresh") }).click();
  await expect(
    page.getByRole("table", { name: "Proxmox nodes" }),
  ).toContainText("12% of 16");
  const sections = page.getByRole("tablist", { name: "lab sections" });
  await sections.getByRole("tab", { name: /^Guests/ }).click();
  const guests = page.getByRole("table", { name: "Proxmox guests" });
  await expect(guests).toContainText("100 web");
  await expect(guests).toContainText("web-01");
  await expect(guests).toContainText("Not linked");
  await guests.getByRole("button", { name: "100 web" }).click();
  await expect(page.getByRole("heading", { name: "100 web" })).toBeVisible();
  await expect(page.getByText("10.0.10.21")).toBeVisible();
  await expect(page.getByRole("table", { name: "Disks" })).toContainText(
    "local-lvm:vm-100-disk-0",
  );
  await page.getByRole("button", { name: "Back", exact: true }).click();
  await sections.getByRole("tab", { name: /^Storage/ }).click();
  await expect(
    page.getByRole("table", { name: "Proxmox storage" }),
  ).toContainText("40 GiB of 400 GiB (10%)");
  await sections.getByRole("tab", { name: "Backups" }).click();
  const guestBackups = page.getByRole("region", { name: "Guest backups" });
  await guestBackups.getByLabel(control("Mode")).selectOption("stop");
  await guestBackups.getByRole("button", { name: "Back up now" }).click();
  assert.deepEqual(backupBody, { vmid: 100, storage: "pbs", mode: "stop" });
  const pveBackups = guestBackups.getByRole("table", {
    name: "Proxmox backups",
  });
  await expect(pveBackups).toContainText("not verified");
  await pveBackups.getByRole("button", { name: control("Verify") }).click();
  assert.deepEqual(verifyBody, {
    volid: pveArchives[0].volid,
    node: "pve1",
    storage: "local-lvm",
  });
  await pveBackups.getByRole("button", { name: control("Restore") }).click();
  assert.deepEqual(pveRestoreBody, {
    volid: pveArchives[0].volid,
    node: "pve1",
    storage: "local-lvm",
    overwrite: false,
  });
  await expect(
    guestBackups.getByRole("list", { name: "Backup activity" }),
  ).toContainText("application-consistent");
  await sections.getByRole("tab", { name: "Updates" }).click();
  const guestUpdates = page.getByRole("region", { name: "Guest updates" });
  await guestUpdates
    .getByLabel(control("Health address"))
    .fill("https://web.example.org/health");
  await guestUpdates.getByRole("button", { name: "Plan update" }).click();
  assert.deepEqual(guestPlanBody, {
    vmid: 100,
    method: "guest-agent",
    environmentId: "",
    reboot: "if-required",
    healthUrl: "https://web.example.org/health",
    rollback: true,
  });
  const guestList = guestUpdates.getByRole("list", {
    name: "Guest update plans",
  });
  await expect(guestList).toContainText("pending");
  await expect(guestUpdates.getByLabel(control("Steps of web"))).toContainText(
    "Guest agent: env DEBIAN_FRONTEND=noninteractive apt-get -y upgrade",
  );
  await guestList.getByRole("button", { name: control("Approve") }).click();
  assert.deepEqual(guestDecision, { approve: true });
  await expect(guestList).toContainText("approved by second-admin");
  await guestList.getByRole("button", { name: "Update web" }).click();
  assert.deepEqual(guestRunBody, { digest: "gd", override: "" });
  await expect(guestList.getByLabel(control("Recovery report"))).toContainText(
    "rolled back and recovered",
  );
  await expect(guestList.getByLabel(control("Recovery report"))).toContainText(
    "snapshot wmi-update-20261011020000",
  );
  await expect(guestList.getByLabel(control("Recovery report"))).toContainText(
    "answers 500",
  );

  // Floating and untagged image references are flagged with their updates.
  const remote = "sha256:" + "ab".repeat(32);
  let decided = null;
  const decision = () => ({
    id: "dec-1",
    at: new Date().toISOString(),
    environmentId: storage.id,
    environment: "storage-01",
    kind: "container",
    target: "web",
    name: "web",
    jobId: "",
    reason:
      "web ran the new version with write access to 1 volume(s) or mount(s), so its data may have changed",
    containers: [
      {
        name: "web",
        image: "nginx:latest",
        imageId: "sha256:" + "a".repeat(64),
      },
    ],
    decision: decided?.decision ?? "",
    note: decided?.note ?? "",
    decidedAt: decided ? new Date().toISOString() : null,
    decidedBy: decided ? "admin" : "",
  });
  await page.route(/\/api\/image-updates\/decisions\/dec-1$/, (route) => {
    decided = route.request().postDataJSON();
    return json(route, decision());
  });
  await page.route(/\/api\/image-updates$/, (route) =>
    json(route, {
      settings: {
        enabled: true,
        intervalMinutes: 360,
        notify: false,
        nextRun: new Date().toISOString(),
        lastRun: null,
        version: 1,
        healthSeconds: 90,
      },
      images: [
        {
          environmentId: storage.id,
          environment: "storage-01",
          image: "nginx:latest",
          state: "available",
          remoteDigest: remote,
          message: "",
          containers: ["web"],
          outdated: ["web"],
          targets: [],
          checkedAt: new Date().toISOString(),
          availableSince: null,
          pinning: {
            kind: "floating",
            risk: "The tag latest moves to new releases without notice",
            pinned: "nginx:latest@" + remote,
          },
        },
        {
          environmentId: storage.id,
          environment: "storage-01",
          image: "redis:7.2.4",
          state: "current",
          remoteDigest: remote,
          message: "",
          containers: ["cache"],
          outdated: [],
          targets: [],
          checkedAt: new Date().toISOString(),
          availableSince: null,
          pinning: { kind: "version" },
        },
      ],
      risky: 1,
      policies: [],
      events: [
        {
          at: new Date().toISOString(),
          environment: "storage-01",
          kind: "container",
          target: "web",
          image: "",
          outcome: "rolled-back",
          message:
            "Not healthy after the update (web is unhealthy). Rolled back to the previous images",
          jobId: "",
        },
      ],
      decisions: [decision()],
    }),
  );
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Image Updates", exact: true })
    .click();
  await expect(page.getByRole("note", { name: "Floating tags" })).toContainText(
    "1 image is referenced by a tag that moves",
  );
  const imageRows = page.getByRole("table", { name: "Images" });
  await expect(
    imageRows.getByRole("row", { name: /nginx:latest/ }),
  ).toContainText("Floating tag");
  await expect(
    imageRows.getByRole("row", { name: /nginx:latest/ }),
  ).toContainText("Pin: nginx:latest@" + remote);
  await expect(
    imageRows.getByRole("row", { name: /redis:7.2.4/ }),
  ).not.toContainText("Floating tag");

  // Unhealthy updates are rolled back; a pending data decision holds back
  // updates until an administrator keeps the data or restores it.
  await expect(page.getByLabel(control("Health window (seconds)"))).toHaveValue(
    "90",
  );
  await expect(
    page.getByRole("list", { name: "Update activity" }),
  ).toContainText("rolled-back");
  const decisions = page.getByRole("region", { name: "Data decisions" });
  await expect(decisions).toContainText("pending");
  await expect(decisions).toContainText("write access to 1 volume");
  await expect(decisions).toContainText(
    "Updates of web wait for this decision",
  );
  await decisions.getByLabel(control("Note for web")).fill("from last night");
  await decisions.getByRole("button", { name: "Restore from backup" }).click();
  await expect(
    page.getByText("Recorded. Restore the data from a snapshot"),
  ).toBeVisible();
  assert.deepEqual(decided, { decision: "restore", note: "from last night" });
  await expect(decisions).toContainText(
    "Restore chosen by admin: from last night",
  );
  await expect(
    decisions.getByRole("button", { name: "Keep the data" }),
  ).toHaveCount(0);

  // Kubernetes volume protection: a quiesced plan, snapshot, drill.
  const k8s = {
    id: "33333333-4444-4555-8666-777777777778",
    name: "prod-k8s",
    endpoint: "https://k8s.example.org:6443",
    tags: [],
    hasTLS: true,
    kind: "kubernetes",
  };
  await page.unroute(/\/api\/environments$/);
  await page.route(/\/api\/environments$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const res = await route.fetch();
    json(route, [...(await res.json()), storage, k8s]);
  });
  await page.route(
    /\/api\/environments\/33333333-4444-4555-8666-777777777778\/(kubernetes|health)$/,
    (route) =>
      json(route, {
        version: "v1.31.2",
        platform: "linux/amd64",
        nodes: [],
        namespaces: ["default", "shop"],
        pods: { Running: 4 },
        podTotal: 4,
        truncated: false,
        snapshotAt: null,
      }),
  );
  const k8sPlans = [];
  let k8sPlanBody, k8sRestoreBody;
  const k8sActions = [];
  await page.route(
    /\/api\/environments\/33333333-4444-4555-8666-777777777778\/kubernetes\/protection$/,
    (route) => {
      if (route.request().method() === "POST") {
        k8sPlanBody = route.request().postDataJSON();
        k8sPlans.push({
          id: "kp-1",
          ...k8sPlanBody,
          version: 1,
          verified: false,
          runs: [],
        });
        return json(route, { id: "kp-1" });
      }
      return json(route, k8sPlans);
    },
  );
  await page.route(
    /\/api\/kubernetes-protection\/kp-1\/(snapshot|drill|restore)$/,
    (route) => {
      const kind = new URL(route.request().url()).pathname.split("/").at(-1);
      k8sActions.push(kind);
      if (kind === "restore") k8sRestoreBody = route.request().postDataJSON();
      const consistency = {
        snapshot:
          "consistent: the workloads writing to the claims were stopped while the snapshots were taken",
        drill:
          "verified: restored into an isolated namespace and the application check passed",
        restore: "restored into shop-restored",
      }[kind];
      k8sPlans[0].runs.unshift({
        id: "kr-" + k8sActions.length,
        kind,
        status: "succeeded",
        jobId: "",
        requestedBy: "admin",
        consistency,
        snapshots:
          kind === "snapshot"
            ? [{ pvc: "data", snapshot: "data-wmi-1", restoreSize: "10Gi" }]
            : [],
        targetNamespace: "",
        createdAt: new Date().toISOString(),
      });
      if (kind === "drill") k8sPlans[0].verified = true;
      return json(route, { id: "", state: "queued" }, 202);
    },
  );
  await page.reload();
  await openArea(page, "Infrastructure");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Kubernetes", exact: true })
    .click();
  await page.getByRole("tab", { name: "Volume protection" }).click();
  const protection = page.getByRole("region", { name: "Volume protection" });
  await protection.getByLabel(control("Plan name")).fill("orders-db");
  await protection.getByLabel(control("Namespace")).selectOption("shop");
  await protection.getByLabel(control("Claims")).fill("data, wal");
  await protection
    .getByLabel(control("Writers to stop"))
    .fill("statefulset/db");
  await protection.getByLabel(control("Drill check image")).fill("postgres:16");
  await protection
    .getByLabel(control("Drill check command"))
    .fill("pg_ctl -D /restore/data/pgdata start");
  await protection.getByRole("button", { name: "Save plan" }).click();
  assert.deepEqual(k8sPlanBody, {
    name: "orders-db",
    namespace: "shop",
    pvcs: ["data", "wal"],
    mode: "quiesce",
    workloads: ["statefulset/db"],
    snapshotClass: "",
    keep: 7,
    verify: {
      image: "postgres:16",
      command: ["sh", "-c", "pg_ctl -D /restore/data/pgdata start"],
      timeoutSeconds: 600,
    },
  });
  const k8sPlan = protection.getByRole("article", { name: "Plan orders-db" });
  await expect(k8sPlan).toContainText("not verified");
  await k8sPlan.getByRole("button", { name: "Snapshot now" }).click();
  await expect(
    k8sPlan.getByRole("list", { name: "Runs of orders-db" }),
  ).toContainText("consistent: the workloads");
  await k8sPlan.getByRole("button", { name: "Run restore drill" }).click();
  await expect(k8sPlan).toContainText("verified by a drill");
  await k8sPlan
    .getByLabel(control("Restore orders-db into namespace"))
    .fill("shop-restored");
  await k8sPlan.getByRole("button", { name: "Restore", exact: true }).click();
  assert.deepEqual(k8sRestoreBody, { targetNamespace: "shop-restored" });
  assert.deepEqual(k8sActions, ["snapshot", "drill", "restore"]);

  // Backup alerts show their details.
  await page.route(/\/api\/alerts\/triage(\?.*)?$/, (route) =>
    json(route, {
      grouped: false,
      groups: [],
      total: 1,
      matching: 1,
      limit: 50,
      offset: 0,
      counts: { open: 1, critical: 1, warning: 0, info: 0 },
      servers: [],
      resources: [],
      alerts: [
        {
          id: 7,
          type: "backup_run",
          level: "critical",
          environmentId: storage.id,
          environment: "storage-01",
          resourceKind: "environment",
          resourceId: storage.id,
          resourceName: "storage-01",
          title: "Backup failed: nightly",
          message: "rest-vault: unreachable",
          details: {
            Policy: "nightly",
            Execution: "job-1",
            Error: "rest-vault: unreachable",
          },
          startedAt: new Date().toISOString(),
          resolvedAt: null,
          deliveries: [],
        },
      ],
    }),
  );
  // The inbox: unread count, mark all read, then all alerts.
  const inboxItems = [
    {
      id: 11,
      alertId: 7,
      event: "open",
      type: "backup_run",
      level: "critical",
      title: "Backup failed: nightly",
      message: "",
      environment: "storage-01",
      createdAt: new Date().toISOString(),
      readAt: null,
    },
    {
      id: 10,
      alertId: 6,
      event: "resolve",
      type: "server_usage_disk",
      level: "warning",
      title: "Disk 85% on storage-01",
      message: "",
      environment: "storage-01",
      createdAt: new Date().toISOString(),
      readAt: null,
    },
  ];
  let readAll = false;
  await page.route(/\/api\/notifications(\?.*)?$/, (route) =>
    json(route, {
      unread: inboxItems.filter((i) => !i.readAt).length,
      attention: 0,
      levels: { critical: 1, warning: 1, info: 0 },
      types: [],
      nextBefore: 0,
      items: inboxItems,
    }),
  );
  await page.route(/\/api\/notifications\/read$/, (route) => {
    readAll = true;
    for (const i of inboxItems) i.readAt = new Date().toISOString();
    return json(route, { read: 2 });
  });
  await page.reload();
  await expect(
    page.getByLabel(control("Notifications: 2 unread")),
  ).toBeVisible();
  await page.getByLabel(control("Notifications: 2 unread")).click();
  const inboxPanel = page.getByRole("dialog", { name: "Notifications" });
  await expect(
    inboxPanel.getByRole("list", { name: "Notification list" }),
  ).toContainText("Backup failed: nightly");
  await expect(
    inboxPanel.getByRole("list", { name: "Notification list" }),
  ).toContainText("Resolved: Disk 85% on storage-01");
  await inboxPanel.getByRole("button", { name: "Mark all read" }).click();
  await expect(
    page.getByLabel(control("Notifications: 0 unread")),
  ).toBeVisible();
  assert.equal(readAll, true);
  // Administrators get Open Events here; the alert details are on Alerts.
  await page.keyboard.press("Escape");
  await openPage(page, "Alerts");
  await expect(
    page.getByLabel(control("Details of Backup failed: nightly")),
  ).toHaveText(
    "Error: rest-vault: unreachable · Execution: job-1 · Policy: nightly",
  );
  // Administrators see deliveries retrying and given up, and retry them.
  const deliveryRows = [
    {
      id: 41,
      alertId: 7,
      alertTitle: "Backup failed: nightly",
      level: "critical",
      alerter: "pager",
      event: "open",
      state: "exhausted",
      attempts: 8,
      maxAttempts: 8,
      nextAttempt: null,
      lastError: "HTTP 503",
      createdAt: new Date().toISOString(),
      sentAt: null,
    },
  ];
  let retried = null;
  await page.route(/\/api\/alert-deliveries(\?.*)?$/, (route) =>
    json(route, {
      pending: 0,
      failed: 0,
      exhausted: deliveryRows.filter((d) => d.state === "exhausted").length,
      deliveries: deliveryRows,
    }),
  );
  await page.route(/\/api\/alert-deliveries\/41\/retry$/, (route) => {
    retried = 41;
    deliveryRows[0].state = "pending";
    deliveryRows[0].attempts = 0;
    return json(route, { ok: true });
  });
  // Deliveries moved from an Alerts tab to the Notifications workspace;
  // the old link still opens them.
  await page.evaluate(() => (location.hash = "#Alerts?tab=deliveries"));
  await expect(page.getByLabel(control("Delivery counts"))).toHaveText(
    "0 waiting · 0 retrying · 1 given up",
  );
  const deliveriesTable = page.getByRole("table", { name: "Alert deliveries" });
  await expect(deliveriesTable).toContainText("HTTP 503");
  await expect(deliveriesTable).toContainText("8 of 8");
  await deliveriesTable.getByRole("button", { name: "Retry now" }).click();
  await expect(deliveriesTable).toContainText("pending");
  assert.equal(retried, 41);

  // The workspace status counts backups needing attention, and opens Backups.
  await page.route(/\/api\/summary$/, async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    body.backups = { policies: 2, attention: 1, failing: 1 };
    return json(route, body);
  });
  await openArea(page, "Overview");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Overview", exact: true })
    .click();
  await expect(page.getByLabel(control("Estate Summary"))).toContainText(
    "1 need attention",
  );
  await openPage(page, "Backups");
  await expect(page.getByRole("tab", { name: "Overview" })).toHaveAttribute(
    "aria-selected",
    "true",
  );

  // Run history retention by severity, and pruning now.
  await openArea(page, "Automation");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Executions", exact: true })
    .click();
  await page.getByRole("button", { name: "Queue settings" }).click();
  await page.getByLabel(control("Keep successful runs (days)")).fill("14");
  await page
    .getByLabel(control("Keep failed, cancelled and interrupted runs (days)"))
    .fill("0");
  await page.getByRole("button", { name: "Save queue settings" }).click();
  await expect(page.getByText("Execution settings saved.")).toBeVisible();
  const jobSettings = await page.evaluate(() =>
    fetch("/api/jobs/settings", { headers: { "X-WMI-Request": "1" } }).then(
      (r) => r.json(),
    ),
  );
  assert.equal(jobSettings.retentionDays, 14);
  assert.equal(jobSettings.problemRetentionDays, 0);
  await page.getByRole("button", { name: "Queue settings" }).click();
  await page.getByRole("button", { name: "Prune now" }).click();
  await expect(
    page.getByText(/Pruned \d+ finished run\(s\) past their retention\./),
  ).toBeVisible();
  await page.getByRole("button", { name: control("Close dialog") }).click();

  // Versions: Core's, the newest release, and each agent's.
  let versionChecked = false;
  const versionOverview = () => ({
    core: "1.4.0",
    development: false,
    update: versionChecked ? "available" : "unknown",
    latest: versionChecked
      ? {
          version: "1.5.0",
          url: "https://git.example.org/releases/v1.5.0",
          releasedAt: new Date().toISOString(),
          checkedAt: new Date().toISOString(),
          error: "",
        }
      : { version: "", url: "", releasedAt: null, checkedAt: null, error: "" },
    feed: "https://git.example.org/api/latest",
    tokenSet: false,
    autoCheck: false,
    version: 1,
    coreUpgrade: {
      eligible: true,
      reason: "",
      image: "registry.example.org/wemanageit/server:latest",
    },
    upgrade: null,
    agentUpgrade: versionChecked
      ? {
          eligible: false,
          reason:
            "Upgrade Core to 1.5.0 first; agents then upgrade to Core's version",
          image: "",
        }
      : { eligible: true, reason: "", image: "" },
    agents: [
      {
        id: storage.id,
        name: "storage-01",
        version: "1.3.0",
        platform: "linux/arm64",
        lastSeen: new Date().toISOString(),
        status: "behind",
        missing: ["host metrics and logs (1.20.0)"],
        upgrade: { eligible: true, reason: "", image: "" },
        lastUpgrade: null,
      },
    ],
  });
  await page.route(/\/api\/versions(\/check)?$/, (route) => {
    if (route.request().method() === "POST") versionChecked = true;
    return json(route, versionOverview());
  });

  // Password resets: the mail server, a person's email, and the signed-out
  // forms (a reset link that does not work is refused).
  await page
    .getByRole("navigation", { name: "Administration" })
    .getByRole("button", { name: control("Settings") })
    .click();
  await page.getByRole("tab", { name: "Updates & Platform" }).click();
  const versionsPanel = page.getByRole("region", { name: "Versions" });
  await expect(versionsPanel.getByLabel(control("Core version"))).toContainText(
    "Core runs 1.4.0 not checked yet",
  );
  await expect(
    versionsPanel.getByRole("table", { name: "Agent versions" }),
  ).toContainText("1.3.0linux/arm64older than Core");
  await versionsPanel.getByRole("button", { name: "Check now" }).click();
  await expect(versionsPanel.getByLabel(control("Core version"))).toContainText(
    "1.5.0 available",
  );
  // Core on :latest upgrades in place; agents wait until Core is current.
  await expect(
    versionsPanel.getByLabel(control("Agent upgrades")),
  ).toContainText("Upgrade Core to 1.5.0 first");
  const upgrade = {
    id: "0a1b2c3d-0000-4000-8000-000000000001",
    kind: "core",
    target: "core",
    name: "Core",
    from: "1.4.0",
    to: "1.5.0",
    status: "running",
    stage: "pull",
    detail: "",
    log: "Backing up the Core database.\nPulling registry.example.org/wemanageit/server:latest.\n",
    startedAt: new Date().toISOString(),
    finishedAt: null,
  };
  let upgradeRequest = null;
  await page.route(/\/api\/versions\/upgrade\/core$/, (route) => {
    upgradeRequest = route.request().postDataJSON();
    return json(route, upgrade, 202);
  });
  await page.route(/\/api\/versions\/upgrades\/[0-9a-f-]+$/, (route) =>
    json(route, upgrade),
  );
  await versionsPanel.getByRole("button", { name: "Upgrade now" }).click();
  const upgradeDialog = page.getByRole("dialog", {
    name: "Upgrade Core to 1.5.0?",
  });
  await expect(
    upgradeDialog.getByLabel(/Back up the Core database first/),
  ).toBeChecked();
  await upgradeDialog.getByRole("button", { name: "Upgrade Core" }).click();
  await expect(page).toHaveURL(new RegExp("#/upgrade/" + upgrade.id));
  assert.deepEqual(upgradeRequest, { backup: true });
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Upgrading WeManageIt to 1.5.0",
  );
  const upgradeSteps = page.getByRole("list", { name: "Upgrade steps" });
  await expect(upgradeSteps.getByRole("listitem")).toHaveCount(4);
  await expect(upgradeSteps.getByRole("listitem").nth(0)).toContainText(
    /Back up the database.*Done/,
  );
  await expect(upgradeSteps.getByRole("listitem").nth(1)).toContainText(
    /Download 1.5.0.*In progress/,
  );
  upgrade.status = "rolled-back";
  upgrade.stage = "done";
  upgrade.detail = "The new version did not become healthy; 1.4.0 runs again";
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "The upgrade was rolled back",
  );
  await page.getByRole("button", { name: "Back to Settings" }).click();
  await expect(versionsPanel.getByLabel(control("Core version"))).toBeVisible();
  // Telemetry is off until turned on, and shows exactly what it sends.
  await page.getByRole("tab", { name: "Observability" }).click();
  const telemetryPanel = page.getByRole("region", { name: "Telemetry" });
  await expect(
    telemetryPanel.getByLabel(control("Send anonymous telemetry weekly")),
  ).not.toBeChecked();
  await telemetryPanel
    .getByRole("button", { name: "Show what is sent" })
    .click();
  const telemetryReport = telemetryPanel.getByLabel(
    control("Telemetry report"),
  );
  await expect(telemetryReport).toContainText(
    '"installation": "(a random ID, made when telemetry is turned on)"',
  );
  await expect(telemetryReport).toContainText('"counts"');
  await expect(telemetryReport).not.toContainText("backup-admin");
  // Second factors: an administrator resets someone's, with a reason.
  let mfaReset = null;
  await page.route(/\/api\/users$/, async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const res = await route.fetch();
    const list = await res.json();
    list.push({
      id: "u-lost",
      username: "lost-phone",
      role: "operator",
      email: "",
      mfa: mfaReset === null,
    });
    return json(route, list);
  });
  await page.route(/\/api\/users\/u-lost\/mfa\/reset$/, (route) => {
    mfaReset = route.request().postDataJSON();
    return json(route, { username: "lost-phone", removed: 3 });
  });
  await page.reload();
  await page
    .getByRole("navigation", { name: "Administration" })
    .getByRole("button", { name: control("Settings") })
    .click();
  await page.getByRole("tab", { name: "People & Access" }).click();
  await page
    .getByRole("button", { name: control("Reset second factors") })
    .click();
  const resetDialog = page.getByRole("dialog");
  await expect(resetDialog).toContainText("signs them out everywhere");
  await resetDialog
    .getByLabel(control("Reason"))
    .fill("Phone lost; confirmed by video call");
  await resetDialog
    .getByRole("button", { name: control("Reset second factors") })
    .click();
  await expect(
    page.getByText("Second factors of lost-phone removed"),
  ).toBeVisible();
  assert.deepEqual(mfaReset, { reason: "Phone lost; confirmed by video call" });
  await expect(
    page.getByRole("button", { name: control("Reset second factors") }),
  ).toHaveCount(0);
  await page.getByRole("tab", { name: "Notifications" }).click();
  const mailPanel = page.getByRole("region", { name: "Mail server" });
  await mailPanel.getByLabel(control("SMTP host")).fill("127.0.0.1");
  await mailPanel.getByLabel(control("Port")).fill("2525");
  await mailPanel.getByLabel(control("Security")).selectOption("none");
  await mailPanel
    .getByLabel(control("Sender"))
    .fill("WeManageIt <noreply@example.com>");
  await mailPanel.getByRole("button", { name: "Save mail server" }).click();
  await expect(mailPanel.getByRole("status")).toHaveText("Mail server saved.");
  await page.getByRole("tab", { name: "People & Access" }).click();
  await page
    .getByLabel(control("Email of backup-admin"))
    .fill("admin@example.com");
  await page.getByLabel(control("Email of backup-admin")).press("Enter");
  const signedOut = await browser.newContext({
    viewport: { width: 1280, height: 900 },
  });
  const anon = await signedOut.newPage();
  await anon.goto(base + "/?reset=not-a-real-token");
  const resetForm = anon.getByRole("form", { name: "Choose a new password" });
  await resetForm
    .getByLabel(fieldLabel("New password"))
    .fill("brand-new-password-1");
  await resetForm
    .getByLabel(control("New password again"))
    .fill("brand-new-password-1");
  await resetForm.getByRole("button", { name: "Set password" }).click();
  await expect(resetForm).toContainText(
    "This reset link is invalid, used or expired",
  );
  await resetForm.getByRole("button", { name: "Back to sign in" }).click();
  await anon.getByRole("button", { name: "Forgot your password?" }).click();
  const forgotForm = anon.getByRole("form", { name: "Reset your password" });
  await forgotForm
    .getByLabel(control("Username or email"))
    .fill("backup-admin");
  await forgotForm.getByRole("button", { name: "Send reset link" }).click();
  // The public address is not set, so resets by email are not available.
  await expect(forgotForm).toContainText(
    "Password reset by email is not set up",
  );
  await signedOut.close();
  await openArea(page, "Backup & Recovery");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Backups", exact: true })
    .click();

  // Installable app: the manifest, the service worker, nothing of the API
  // in its cache, and the shell offline.
  const pwa = await browser.newContext({
    viewport: { width: 1280, height: 900 },
  });
  const app = await pwa.newPage();
  await app.goto(base + "/");
  const manifest = await app.evaluate(async () => {
    const link = document.querySelector('link[rel="manifest"]');
    const r = await fetch(link.href);
    return { type: r.headers.get("content-type"), body: await r.json() };
  });
  assert.equal(manifest.type, "application/manifest+json");
  assert.equal(manifest.body.display, "standalone");
  assert.ok(
    manifest.body.icons.some(
      (i) => i.sizes === "512x512" && i.purpose === "maskable",
    ),
  );
  for (const icon of manifest.body.icons) {
    const ok = await app.evaluate(
      (src) => fetch(src).then((r) => r.ok),
      icon.src,
    );
    assert.ok(ok, icon.src);
  }
  const worker = await app.evaluate(() =>
    navigator.serviceWorker.ready.then((r) => r.active.scriptURL),
  );
  assert.ok(worker.endsWith("/sw.js"));
  await app.reload();
  await app.evaluate(() => fetch("/api/auth/status").then((r) => r.json()));
  const cached = await app.evaluate(async () => {
    const keys = [];
    for (const name of await caches.keys())
      for (const r of await (await caches.open(name)).keys())
        keys.push(new URL(r.url).pathname);
    return keys;
  });
  assert.ok(cached.includes("/"), "shell not cached: " + cached.join(", "));
  assert.ok(
    !cached.some((p) => p.startsWith("/api/")),
    "API cached: " + cached.join(", "),
  );
  await pwa.setOffline(true);
  await app.reload();
  await expect(app.locator("#root")).not.toBeEmpty();
  await pwa.setOffline(false);
  await pwa.close();

  // Authenticator setup shows a QR code of the setup address.
  await page.route(/\/api\/me\/totp\/begin$/, (route) =>
    json(route, {
      challenge: "c",
      secret: "JBSWY3DPEHPK3PXP",
      uri: "otpauth://totp/WeManageIt:backup-admin?secret=JBSWY3DPEHPK3PXP&issuer=WeManageIt",
    }),
  );
  await accountMenu(page);
  await page
    .getByRole("button", { name: control("Sign-In and Security") })
    .click();
  // A display name, shown instead of the unchanged username.
  const profile = page.getByRole("region", { name: "Name", exact: true });
  await expect(profile).toContainText(
    "You sign in as backup-admin, which does not change.",
  );
  await profile.getByLabel(control("Display name")).fill("Backup Admin");
  await profile.getByRole("button", { name: "Save name" }).click();
  await expect(profile.getByRole("status")).toHaveText(
    "Name saved; it shows after you reload.",
  );
  await page.reload();
  await accountMenu(page);
  await expect(page.locator(".head-identity")).toContainText("Backup Admin");
  await expect(page.locator(".head-identity")).toContainText("backup-admin");
  await page
    .getByRole("button", { name: control("Sign-In and Security") })
    .click();
  await page.getByRole("button", { name: "Set up authenticator" }).click();
  const qr = page
    .getByRole("dialog")
    .getByRole("img", { name: "Authenticator QR code" });
  await expect(qr).toBeVisible();
  assert.ok(
    (await qr.getAttribute("src")).startsWith("data:image/png;base64,"),
  );
  await page
    .getByRole("dialog")
    .getByRole("button", { name: control("Close dialog") })
    .click();
  await openArea(page, "Backup & Recovery");
  await page
    .getByRole("navigation", { name: "Main navigation", exact: true })
    .getByRole("button", { name: "Backups", exact: true })
    .click();

  // The Core database tab keeps its snapshots.
  await page.getByRole("tab", { name: "Core database" }).click();
  await expect(
    page.getByRole("button", { name: "Back up now" }).first(),
  ).toBeVisible();

  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("tab", { name: "Policies" }).click();
  assert.ok(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth + 1,
    ),
    "Backups overflows on mobile",
  );
  assert.deepEqual(errors, []);
  console.log(
    "Backup policy browser checks passed: repository with write-only secrets, policy editor with paths, volumes, a command, exclusions, schedule, hook and variables, source check, policy list, history, run now, health check pings, bandwidth limits, key rotation, revocation and reveal, snapshot catalog, coverage and update gate, overview with drill-downs, workspace status card, host uptime, restart and package updates with reviewed plans and runs, Proxmox discovery, guest backups with verification and restores, and guest updates with approval and recovery reports, floating image tags, Kubernetes volume protection with drills, backup alert details, the notification inbox and alert deliveries, password reset forms and mail settings, run retention by severity, versions and update availability, telemetry off by default with its preview, MFA reset, authenticator QR codes and display names, the installable app and its service worker, update health window and data decisions after rollbacks, Core database tab and mobile layout.",
  );
} finally {
  await browser.close();
  server?.kill();
}
