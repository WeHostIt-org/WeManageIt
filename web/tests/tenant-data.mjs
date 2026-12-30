import { readFileSync } from "node:fs";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's data (docs/TENANTS.md, "A Tenant's Data"): its health, exports
// from both sides, importing one and the Erase panel, against a real,
// disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-data-${name}.png`,
    fullPage: true,
  });
const browser = await chromium.launch({
  timeout: 20_000,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE,
});
const errors = [];
const person = async (size = { width: 1440, height: 900 }) => {
  const context = await browser.newContext({ baseURL: base, viewport: size });
  const page = await context.newPage();
  page.setDefaultTimeout(10_000);
  page.on("pageerror", (e) => errors.push(e.message));
  return page;
};
const call = (page, path, method = "GET", body) =>
  page.evaluate(
    async ([path, method, body]) => {
      const r = await fetch("/api" + path, {
        method,
        headers: { "Content-Type": "application/json", "X-WMI-Request": "1" },
        body: body && JSON.stringify(body),
      });
      if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`);
      return r.status === 204 ? null : r.json();
    },
    [path, method, body],
  );
let staff;
// openTenant opens Northwind from the list of tenants.
const openTenant = async () => {
  await staff.goto("/#Tenants");
  await staff.reload();
  await staff.getByRole("button", { name: /^Northwind$/ }).click();
};
const region = (page, name) => page.getByRole("region", { name, exact: true });
try {
  staff = await person();
  await staff.goto("/");
  const first = (name) => staff.getByLabel(fieldLabel(name));
  await first("Setup token").fill(WMI_SETUP_TOKEN);
  await first("Username").fill("alex");
  await first("Password").fill("a-long-enough-password");
  await createWorkspace(staff);
  const settings = await call(staff, "/tenancy/settings");
  await call(staff, "/tenancy/settings", "PUT", {
    enabled: true,
    version: settings.version,
  });
  const made = await call(staff, "/tenants", "POST", {
    slug: "northwind",
    name: "Northwind",
    ownerInvitation: true,
  });
  const password = "a-long-enough-password";
  const olga = await person();
  await olga.goto("/");
  await call(olga, "/tenancy/invitations/accept", "POST", {
    token: made.invitation.token,
    username: "olga",
    password,
  });
  await call(olga, "/auth/login", "POST", { username: "olga", password });
  await olga.goto("/");
  const space = await call(olga, "/docs/spaces", "POST", {
    key: "handbook",
    name: "Handbook",
    visibility: "internal",
  });
  await call(olga, "/docs/pages", "POST", {
    spaceId: space.id,
    title: "Welcome",
    body: "Hello.",
  });
  await call(olga, "/tenant/secrets", "POST", {
    name: "DB_PASSWORD",
    value: "hidden",
  });

  // The Owner exports the Activity from its page.
  await olga.goto("/#tenant/activity");
  const own = region(olga, "Data");
  await own.getByRole("button", { name: "Export Activity" }).click();
  await olga
    .getByRole("dialog", { name: "Export Activity" })
    .getByRole("button", { name: "Export", exact: true })
    .click();
  await expect(own.getByText(/records, signed/)).toBeVisible();
  await shot(olga, "owner");

  // Staff see the tenant's health and export everything.
  await openTenant();
  const health = region(staff, "Health");
  await health.getByRole("button", { name: "Check Now" }).click();
  await expect(health.getByText("of 100")).toBeVisible();
  const data = region(staff, "Data");
  await data.getByRole("button", { name: "Export Everything" }).click();
  await staff
    .getByRole("dialog", { name: "Export Everything" })
    .getByRole("button", { name: "Export", exact: true })
    .click();
  await expect(data.getByText(/No secret values/)).toBeVisible();
  const erase = region(staff, "Erase");
  await expect(
    erase.getByRole("button", { name: "Erase Tenant" }),
  ).toBeDisabled();
  await expect(erase.getByText(/Archive the tenant first/)).toBeVisible();
  await shot(staff, "tenant");
  const [download] = await Promise.all([
    staff.waitForEvent("download"),
    data.getByRole("link", { name: "Download Full Export" }).click(),
  ]);
  const file = await download.path();
  if (readFileSync(file).subarray(0, 2).toString() !== "PK")
    throw new Error("the export is not a zip file");
  if (download.suggestedFilename() !== "northwind-export.zip")
    throw new Error("the export is called " + download.suggestedFilename());

  // Import it: the slug is taken here, and the file says what comes.
  await staff.goto("/#Tenants");
  await staff.reload();
  await staff.getByRole("button", { name: "Import a Tenant" }).click();
  const dialog = staff.getByRole("dialog", { name: "Import a Tenant" });
  await dialog.getByLabel(fieldLabel("Export File (.zip)")).setInputFiles({
    name: "x.zip",
    mimeType: "application/zip",
    buffer: Buffer.from("no"),
  });
  await dialog.getByRole("button", { name: "Check File" }).click();
  await expect(dialog.getByText(/not a complete zip file/)).toBeVisible();
  await dialog.getByLabel(fieldLabel("Export File (.zip)")).setInputFiles(file);
  await dialog.getByRole("button", { name: "Check File" }).click();
  await expect(dialog.getByLabel(fieldLabel("Slug"))).toHaveValue(
    "northwind-2",
  );
  await expect(dialog.getByRole("row", { name: /^Docs 1 / })).toBeVisible();
  await expect(dialog.getByText(/not a complete zip file/)).toHaveCount(0);
  await shot(staff, "import");
  await dialog.getByLabel(fieldLabel("Name")).fill("Northwind Moved");
  await dialog.getByRole("button", { name: "Import", exact: true }).click();
  const done = staff.getByRole("dialog", { name: /Is Imported/ });
  await expect(done.getByText("DB_PASSWORD")).toBeVisible();
  await expect(done.getByText(/tenant-invite=/)).toBeVisible();
  await shot(staff, "imported");
  await done.getByRole("button", { name: "Done" }).click();
  await expect(
    staff.getByRole("button", { name: "Northwind Moved" }),
  ).toBeVisible();

  // An archived tenant waits for its retention.
  await call(staff, `/tenants/${made.tenant.id}/archive`, "POST", {
    confirm: "northwind",
    retentionDays: 30,
  });
  await openTenant();
  await expect(erase.getByText(/kept until its retention ends/)).toBeVisible();
  await expect(health).toHaveCount(0);

  // What the dialog and the report look like, with the retention over.
  const state = await call(staff, `/tenants/${made.tenant.id}/erasure`);
  await staff.route("**/api/tenants/*/erasure", (route) =>
    route.request().method() === "POST"
      ? route.fulfill({
          status: 202,
          json: { ...state, problem: "", status: "running" },
        })
      : route.fulfill({ json: { ...state, allowed: true, problem: "" } }),
  );
  await openTenant();
  await erase.getByRole("button", { name: "Erase Tenant" }).click();
  const ask = staff.getByRole("dialog", { name: /Erase/ });
  const go = ask.getByRole("button", { name: "Erase Tenant" });
  await expect(go).toBeDisabled();
  await shot(staff, "erase");
  await ask
    .getByLabel(fieldLabel("Type northwind to confirm"))
    .fill("northwind");
  await go.click();
  await expect(erase.getByText(/Being erased/)).toBeVisible();
  await staff.unroute("**/api/tenants/*/erasure");
  await staff.route("**/api/tenants/*/erasure", (route) =>
    route.fulfill({
      json: {
        ...state,
        problem: "",
        status: "done",
        report: {
          erasedAt: new Date().toISOString(),
          erasedBy: "alex",
          tables: [{ name: "docs_pages", records: 1 }],
          records: 214,
          logLines: 1200,
          activity: 41,
          keyDestroyed: true,
          leftAfter: 0,
          checkedAt: new Date().toISOString(),
          remains: ["The tenant's slug and name."],
        },
      },
    }),
  );
  await expect(erase.getByText("What Remains")).toBeVisible();
  await shot(staff, "erased");

  const phone = await person({ width: 390, height: 844 });
  await phone.goto("/");
  await call(phone, "/auth/login", "POST", { username: "olga", password });
  await phone.goto("/#tenant/activity");
  await phone.reload();
  await call(phone, "/me").catch(() => {});
  const wide = await phone.evaluate(
    () => document.documentElement.scrollWidth > innerWidth,
  );
  if (wide) throw new Error("the page is wider than a phone");
  if (errors.length) throw new Error(errors.join("\n"));
  console.log("tenant data: ok");
} finally {
  await browser.close();
}
