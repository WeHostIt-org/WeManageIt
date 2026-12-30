import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// Search This Tenant and Quick Access (docs/TENANTS.md) against a real,
// disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-search-${name}.png`,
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
    if (
      r.status() >= 400 &&
      /\/api\/(tenant|docs|runbook|incident|errors|ipam)/.test(r.url())
    )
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
  const password = "a-long-enough-password";
  const join = async (page, token, username) => {
    await page.goto("/");
    await call(page, "/tenancy/invitations/accept", "POST", {
      token,
      username,
      password,
    });
    await call(page, "/auth/login", "POST", { username, password });
    await page.goto("/");
  };
  const olga = await person();
  await join(olga, made.invitation.token, "olga");
  const invited = await call(olga, "/tenant/invitations", "POST", {
    role: "viewer",
  });
  const vera = await person({ width: 390, height: 844 });
  await join(vera, invited.token ?? invited.invitation.token, "vera");

  const space = await call(olga, "/docs/spaces", "POST", {
    key: "ops",
    name: "Operations",
    visibility: "internal",
  });
  await call(olga, "/docs/pages", "POST", {
    spaceId: space.id,
    title: "Restart the Shop",
    body: "# Restart",
  });
  await call(olga, "/incidents", "POST", {
    title: "Shop is slow",
    severity: 3,
  });

  // Ctrl+K lists the pages, then finds by name.
  await olga.keyboard.press("Control+k");
  const palette = olga.getByRole("dialog", { name: "Search Northwind" });
  const box = palette.getByRole("combobox");
  await expect(box).toBeFocused();
  await expect(palette.getByRole("option", { name: "Stacks" })).toBeVisible();
  await box.fill("shop");
  const page = palette.getByRole("option", { name: /Restart the Shop/ });
  await expect(page).toBeVisible();
  await expect(
    palette.getByRole("option", { name: /Shop is slow/ }),
  ).toBeVisible();
  await shot(olga, "results");
  await page.click();
  await expect(palette).toHaveCount(0);
  await expect(
    olga.getByRole("heading", { name: "Restart the Shop" }).first(),
  ).toBeVisible();

  // The keyboard opens an incident from another page.
  await olga.keyboard.press("Control+k");
  await box.fill("slow");
  await expect(
    palette.getByRole("option", { name: /Shop is slow/ }),
  ).toBeVisible();
  await box.press("Enter");
  await expect(
    olga.getByRole("heading", { name: /Shop is slow/ }).first(),
  ).toBeVisible();
  await olga.keyboard.press("Control+k");
  await box.fill("zzz");
  await expect(palette.getByText("Nothing matches")).toBeVisible();
  await olga.keyboard.press("Escape");
  await expect(palette).toHaveCount(0);

  // The star keeps a page in Quick Access, in the order its owner likes.
  await go(olga, "Logs");
  await olga.getByRole("button", { name: "Quick Access: Logs" }).click();
  await go(olga, "Stacks");
  await olga.getByRole("button", { name: "Quick Access: Stacks" }).click();
  const quick = olga.getByRole("group", { name: "Quick Access" });
  await expect(quick.getByRole("button")).toHaveText(["", "Logs", "Stacks"]);
  await quick.getByRole("button", { name: "Arrange Quick Access" }).click();
  await olga.getByRole("button", { name: "Move Up: Stacks" }).click();
  await shot(olga, "arrange");
  await olga.keyboard.press("Escape");
  await expect(quick.getByRole("button")).toHaveText(["", "Stacks", "Logs"]);
  await shot(olga, "quick");
  await olga.reload();
  await expect(quick.getByRole("button")).toHaveText(["", "Stacks", "Logs"]);
  await quick.getByRole("button", { name: "Logs" }).click();
  await expect(
    olga.getByRole("heading", { name: "Logs", level: 1 }),
  ).toBeVisible();
  await olga.getByRole("button", { name: "Quick Access: Logs" }).click();
  await expect(quick.getByRole("button")).toHaveText(["", "Stacks"]);

  // On a phone, with a Viewer's pages and nobody else's Quick Access.
  await vera.getByRole("button", { name: "Search This Tenant" }).click();
  const small = vera.getByRole("dialog", { name: "Search Northwind" });
  await expect(small.getByRole("option", { name: "Activity" })).toHaveCount(0);
  await small.getByRole("combobox").fill("shop");
  await expect(
    small.getByRole("option", { name: /Restart the Shop/ }),
  ).toBeVisible();
  await shot(vera, "phone");
  await expect(vera.getByRole("group", { name: "Quick Access" })).toHaveCount(
    0,
  );
  await vera.keyboard.press("Escape");
  await shot(vera, "phone-page");
  expect(errors).toEqual([]);
  console.log("tenant-search: all checks passed");
} finally {
  await browser.close();
}
