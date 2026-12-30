import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// AI Knowledge in a tenant (docs/AI-ASSISTANT.md, "Inside a Tenant") against
// a real, disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-knowledge-${name}.png`,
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
    else if (
      r.status() >= 400 &&
      /\/api\/(tenant|docs|incidents)\b/.test(r.url())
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

  // Something to know: a page and an incident.
  const space = await call(olga, "/docs/spaces", "POST", {
    name: "Shop",
    key: "shop",
    visibility: "internal",
  });
  const page = await call(olga, "/docs/pages", "POST", {
    spaceId: space.id,
    title: "Bring the Shop Back",
    body: "After an outage, restart the shop and empty its queue.",
  });
  expect(page.id).toBeTruthy();
  await call(olga, "/incidents", "POST", {
    title: "Shop outage on Sunday",
    severity: 3,
  });

  await go(olga, "AI Knowledge");
  await expect(olga.getByText("AI Knowledge Is Off")).toBeVisible();
  await shot(olga, "off");
  await olga.getByRole("button", { name: "Turn On AI Knowledge" }).click();
  await expect(olga.getByText(/^\d+ passages$/).first()).toBeVisible();
  await olga
    .getByLabel(fieldLabel("What Are You Looking For?"))
    .fill("How do we restart the shop after an outage?");
  await olga.getByRole("button", { name: "Search", exact: true }).click();
  const results = olga.getByRole("list", { name: "Results" });
  await expect(results.getByRole("listitem")).toHaveCount(2);
  await shot(olga, "found");
  await results.getByRole("link", { name: "Bring the Shop Back" }).click();
  await expect(
    olga.getByRole("heading", { name: "Bring the Shop Back" }).first(),
  ).toBeVisible();

  // A Viewer searches on a phone and changes nothing.
  await vera.goto("/#tenant/knowledge");
  await vera
    .getByLabel(fieldLabel("What Are You Looking For?"))
    .fill("shop outage");
  await vera.getByRole("button", { name: "Search", exact: true }).click();
  await expect(
    vera.getByRole("link", { name: "Shop outage on Sunday" }),
  ).toBeVisible();
  for (const name of ["Index Again", "Turn Off"])
    await expect(vera.getByRole("button", { name })).toHaveCount(0);
  await shot(vera, "phone");

  await go(olga, "AI Knowledge");
  await olga.getByRole("button", { name: "Turn Off" }).click();
  await olga
    .getByRole("alertdialog")
    .or(olga.getByRole("dialog"))
    .getByRole("button", { name: "Turn Off" })
    .click();
  await expect(olga.getByText("AI Knowledge Is Off")).toBeVisible();
  expect(errors).toEqual([]);
  console.log("tenant-knowledge: all checks passed");
} finally {
  await browser.close();
}
