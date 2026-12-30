import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// Resellers (docs/TENANTS.md, "Resellers"): the platform's Reseller tab and a
// reseller's Customers page, against a real, disposable Core. Set
// WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-resellers-${name}.png`,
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
  page.setDefaultTimeout(8_000);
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
      return r.json();
    },
    [path, method, body],
  );
const menu = (page) => page.getByRole("navigation", { name: "Tenant pages" });
try {
  const staff = await person();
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
  for (const name of ["Starter", "Business"])
    await call(staff, "/tenancy/plans", "POST", {
      name,
      limits: { members: { hard: 10 } },
    });
  const made = await call(staff, "/tenants", "POST", {
    slug: "contoso",
    name: "Contoso Hosting",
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
  await expect(menu(olga).getByRole("button", { name: "Usage" })).toBeVisible();
  await expect(
    menu(olga).getByRole("button", { name: "Customers" }),
  ).toHaveCount(0);

  // The platform makes the tenant a reseller.
  await staff.goto("/#Tenants");
  await staff.reload();
  await staff.getByRole("button", { name: "Contoso Hosting" }).click();
  await staff.getByRole("tab", { name: "Reseller" }).click();
  await staff.getByLabel("Contoso Hosting Is a Reseller").check();
  await staff.getByLabel("Most Customers").fill("2");
  await staff.getByLabel("Starter").check();
  await staff.getByRole("button", { name: "Save Reseller" }).click();
  await expect(staff.getByText("Reseller settings saved.")).toBeVisible();
  await expect(
    staff.getByRole("heading", { name: "Customers, 0 of 2" }),
  ).toBeVisible();

  // Its owner creates a customer.
  await olga.reload();
  await menu(olga).getByRole("button", { name: "Customers" }).click();
  await expect(olga.getByText("No Customers Yet")).toBeVisible();
  await olga.getByRole("button", { name: "Create Customer" }).click();
  const dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Northwind Shop");
  await dialog.getByLabel(fieldLabel("Slug")).fill("northwind");
  await expect(dialog.getByLabel("Plan").locator("option")).toHaveText([
    "Choose a Plan",
    "Starter",
  ]);
  await dialog.getByLabel("Plan").selectOption({ label: "Starter" });
  await shot(olga, "create");
  await dialog.getByRole("button", { name: "Create Customer" }).click();
  await expect(olga.getByLabel("Invitation link")).toHaveValue(
    /tenant-invite=wmiti_/,
  );
  await expect(olga.getByText("1 of 2 customers.")).toBeVisible();
  await shot(olga, "customers");

  // Suspends and resumes it.
  await olga.getByRole("button", { name: "Open Northwind Shop" }).click();
  await expect(
    olga.getByRole("heading", { name: "Northwind Shop" }),
  ).toBeVisible();
  await olga.getByRole("button", { name: "Suspend" }).click();
  await dialog.getByLabel("Reason").fill("Contract ended");
  await dialog.getByRole("button", { name: "Suspend Tenant" }).click();
  await expect(olga.getByText("Suspended: Contract ended")).toBeVisible();
  await shot(olga, "customer");
  await olga.getByRole("button", { name: "Resume" }).click();
  await expect(olga.getByText("Suspended: Contract ended")).toHaveCount(0);

  // Changes it.
  await olga.getByRole("button", { name: "Edit" }).click();
  await dialog.getByLabel(fieldLabel("Name")).fill("Northwind Market");
  await dialog.getByRole("button", { name: "Save Customer" }).click();
  await expect(
    olga.getByRole("heading", { name: "Northwind Market" }),
  ).toBeVisible();

  // The platform sees it from both sides.
  await staff.reload();
  await expect(staff.getByText("Customer of Contoso Hosting")).toBeVisible();
  await staff.getByRole("button", { name: "Contoso Hosting" }).click();
  await staff.getByRole("tab", { name: "Reseller" }).click();
  await expect(
    staff.getByRole("heading", { name: "Customers, 1 of 2" }),
  ).toBeVisible();
  await shot(staff, "platform");
  await staff.getByRole("button", { name: "Open Northwind Market" }).click();
  await staff.getByRole("tab", { name: "Reseller" }).click();
  await expect(staff.getByText("so it can't be a reseller")).toBeVisible();

  // In with support access, read-only, and named as such.
  await olga.setViewportSize({ width: 390, height: 844 });
  await shot(olga, "phone");
  const wide = await olga.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  expect(wide).toBeLessThanOrEqual(0);
  await olga.setViewportSize({ width: 1440, height: 900 });
  await olga.getByRole("button", { name: "Support Access" }).click();
  await dialog.getByLabel("Reason").fill("Help with a deploy");
  await dialog.getByRole("button", { name: "Enter Tenant" }).click();
  await expect
    .poll(async () => (await call(olga, "/tenancy/me")).current?.slug)
    .toBe("northwind");
  await expect(olga.getByText(/support access/i).first()).toBeVisible();
  await expect(
    menu(olga).getByRole("button", { name: "Customers" }),
  ).toHaveCount(0);
  expect(errors).toEqual([]);
  console.log("tenant resellers: passed");
} finally {
  await browser.close();
}
