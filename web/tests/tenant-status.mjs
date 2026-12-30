import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's status page (docs/STATUS-PAGES.md, "Inside a Tenant") against
// a real, disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-status-${name}.png`,
    fullPage: true,
  });

const browser = await chromium.launch({
  timeout: 20_000,
  executablePath: process.env.WMI_BROWSER_EXECUTABLE,
});
const errors = [];
const expected = [];
const person = async (size = { width: 1440, height: 900 }) => {
  const context = await browser.newContext({ baseURL: base, viewport: size });
  const page = await context.newPage();
  page.setDefaultTimeout(8_000);
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("response", (r) => {
    if (expected.length && String(r.status()) === expected[0]) expected.shift();
    else if (r.status() >= 400 && /\/api\/tenant\b/.test(r.url()))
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

  // An empty page, then a service, an update, a domain and publishing.
  await go(olga, "Status Page");
  await expect(
    olga.getByRole("heading", { name: "Status Page", level: 1 }),
  ).toBeVisible();
  await expect(olga.getByText("No Services")).toBeVisible();
  await expect(olga.getByRole("link", { name: "View Page" })).toHaveCount(0);
  await shot(olga, "empty");
  await olga.getByRole("button", { name: "Add Service" }).click();
  const service = olga.getByRole("dialog", { name: "Add Service" });
  await service.getByLabel(fieldLabel("Name")).fill("Shop");
  await service.getByLabel(fieldLabel("Address")).fill("http://10.0.0.1");
  expected.push("400");
  await service.getByRole("button", { name: "Add Service" }).click();
  await expect(
    service.getByText(/on the public internet: checks/),
  ).toBeVisible();
  await service
    .getByLabel(fieldLabel("Address"))
    .fill("tcp://shop.example.com:443");
  await expect(service.getByLabel(fieldLabel("Text to Look For"))).toHaveCount(
    0,
  );
  await service
    .getByLabel(fieldLabel("Address"))
    .fill("https://shop.example.com");
  await service.getByLabel(fieldLabel("Text to Look For")).fill("Cart");
  await shot(olga, "service");
  await service.getByRole("button", { name: "Add Service" }).click();
  const services = olga
    .getByRole("region", { name: "Services", exact: true })
    .first();
  await expect(services.getByRole("row", { name: /Shop/ })).toContainText(
    "Looks for “Cart”",
  );

  await olga.getByRole("button", { name: "Post an Update" }).click();
  const update = olga.getByRole("dialog", { name: "Post an Update" });
  await update.getByLabel(fieldLabel("Title")).fill("Slow checkout");
  await update
    .getByLabel(fieldLabel("What Is Happening"))
    .fill("We are on it.");
  await update.getByLabel("Shop").check();
  await update.getByRole("button", { name: "Post Update" }).click();
  await expect(olga.getByRole("row", { name: /Slow checkout/ })).toContainText(
    "Investigating",
  );

  await olga.getByRole("button", { name: "Add Domain" }).click();
  const domain = olga.getByRole("dialog", { name: "Add Domain" });
  await domain
    .getByLabel(fieldLabel("Name"))
    .fill("status.northwind.example.org");
  await domain.getByRole("button", { name: "Add Domain" }).click();
  await expect(olga.getByText("Waiting for DNS")).toBeVisible();
  await expect(olga.getByLabel("TXT record name")).toHaveValue(
    "_wemanageit-status.status.northwind.example.org",
  );

  await expect(olga.getByText(/^CNAME record/).first()).toBeVisible();
  await olga.getByLabel(fieldLabel("Title")).fill("Northwind Status");
  await olga.getByLabel("Published").check();
  await olga.getByRole("button", { name: "Save Page" }).click();
  await expect(olga.getByText("Visitors see it within seconds.")).toBeVisible();
  await expect(olga.getByRole("link", { name: "View Page" })).toHaveAttribute(
    "href",
    /\/status\/northwind$/,
  );
  await shot(olga, "full");

  // What a visitor reads, signed out.
  const visitor = await person();
  await visitor.goto("/status/northwind");
  await expect(
    visitor.getByRole("heading", { name: "Northwind Status" }),
  ).toBeVisible();
  await expect(
    visitor.getByRole("heading", { name: "Slow checkout" }),
  ).toBeVisible();
  await expect(visitor.getByText("Affects Shop")).toBeVisible();
  await shot(visitor, "public");

  // A Viewer on a phone reads it and changes nothing.
  await vera.goto("/#tenant/status-page");
  await expect(vera.getByText("Shop").first()).toBeVisible();
  for (const name of [
    "Add Service",
    "Post an Update",
    "Add Domain",
    "Save Page",
  ])
    await expect(vera.getByRole("button", { name })).toHaveCount(0);
  await shot(vera, "phone");
  expect(errors).toEqual([]);
  console.log("tenant-status: all checks passed");
} finally {
  await browser.close();
}
