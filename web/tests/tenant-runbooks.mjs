import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's own Runbooks (docs/RUNBOOKS.md) against a real, disposable
// Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-runbooks-${name}.png`,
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
  page.on("response", (r) => {
    if (r.status() >= 400 && r.url().includes("/api/runbook"))
      errors.push(`${r.status()} ${r.url()}`);
  });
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
      const text = await r.text();
      if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
      return text ? JSON.parse(text) : null;
    },
    [path, method, body],
  );
const go = (page, name) =>
  page
    .getByRole("navigation", { name: "Tenant pages" })
    .getByRole("button", { name: new RegExp(`^${name}( \\d+)?$`) })
    .click();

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
  const made = await call(staff, "/tenants", "POST", {
    slug: "northwind",
    name: "Northwind",
    ownerInvitation: true,
  });
  const olga = await person();
  await olga.goto("/");
  const password = "a-long-enough-password";
  await call(olga, "/tenancy/invitations/accept", "POST", {
    token: made.invitation.token,
    username: "olga",
    password,
  });
  await call(olga, "/auth/login", "POST", { username: "olga", password });
  await olga.goto("/");

  // A Runbook, made, published and run in the browser.
  await go(olga, "Runbooks");
  await olga.getByRole("button", { name: "New Runbook" }).first().click();
  const dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Night Shift Rounds");
  await dialog.getByRole("button", { name: "Create Runbook" }).click();
  await expect(olga.getByRole("tab", { name: "Versions" })).toBeVisible();
  // What works with the platform's own items is not offered.
  await expect(olga.getByRole("tab", { name: /Applies To/ })).toHaveCount(0);
  const kind = olga.getByLabel("Step kind");
  if ((await kind.locator("option").count()) !== 3)
    throw new Error("a tenant is offered other steps than its three");
  await olga.getByRole("button", { name: "Add Step" }).click();
  await olga.getByLabel(fieldLabel("Title")).fill("Check the pumps");
  await shot(olga, "editor");
  await olga.getByRole("button", { name: "Save Draft" }).click();
  await olga.getByRole("button", { name: "Publish", exact: true }).click();
  await olga
    .getByRole("dialog")
    .getByRole("button", { name: "Confirm" })
    .click();
  await olga.getByRole("button", { name: "Start Run", exact: true }).click();
  await olga
    .getByRole("dialog")
    .getByRole("button", { name: "Start Run" })
    .click();
  // A new Runbook begins with one step, and another was added.
  const done = olga.getByRole("button", { name: "Mark Done" });
  await done.first().click();
  await expect(olga.getByText("1 of 2").first()).toBeVisible();
  await done.first().click();
  await expect(olga.getByRole("button", { name: "Finish Run" })).toBeEnabled();
  await shot(olga, "run");
  await olga.getByRole("button", { name: "Finish Run" }).click();
  const confirm = olga.getByRole("dialog").getByRole("button", {
    name: /Finish Run|Confirm/,
  });
  await confirm.click({ timeout: 1500 }).catch(() => undefined);
  await expect(olga.getByRole("button", { name: "Finish Run" })).toHaveCount(0);

  // The address opens the run again, and another page leaves it.
  const run = new URL(olga.url()).hash;
  if (!run.startsWith("#runbook-run/")) throw new Error(`address ${run}`);
  await go(olga, "Members");
  if (olga.url().includes("#runbook")) throw new Error("the address stays");
  await olga.evaluate((hash) => (location.hash = hash), run);
  await expect(olga.getByText("Check the pumps").first()).toBeVisible();
  await go(olga, "Runbooks");
  // Its own button leads from a run back to the list.
  await expect(olga.getByRole("button", { name: "New Runbook" })).toBeVisible();
  await expect(olga.getByText("Night Shift Rounds").first()).toBeVisible();
  await shot(olga, "list");

  // A viewer reads, and is offered nothing that writes.
  const invited = await call(olga, "/tenant/invitations", "POST", {
    role: "viewer",
  });
  const vic = await person({ width: 390, height: 844 });
  await vic.goto("/");
  await call(vic, "/tenancy/invitations/accept", "POST", {
    token: invited.token ?? invited.invitation.token,
    username: "vic",
    password,
  });
  await call(vic, "/auth/login", "POST", { username: "vic", password });
  await vic.goto("/#Runbooks");
  await vic.reload();
  await expect(vic.getByText("Night Shift Rounds").first()).toBeVisible();
  await expect(vic.getByRole("button", { name: "New Runbook" })).toHaveCount(0);
  const wide = await vic.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  if (wide > 0) throw new Error(`the phone page is ${wide}px too wide`);
  await shot(vic, "phone");
  if (errors.length) throw new Error(errors.join("\n"));
  console.log("Tenant Runbooks: all checks passed");
} finally {
  await browser.close();
}
