import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's own Docs (docs/DOCS-WORKSPACE.md) against a real, disposable
// Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({ path: `${shots}/tenant-docs-${name}.png`, fullPage: true });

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
    if (r.status() >= 400 && r.url().includes("/api/docs/"))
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

  // A space and a page, made in the browser.
  await go(olga, "Docs");
  await expect(olga.getByText("No Spaces Yet")).toBeVisible();
  await shot(olga, "empty");
  await olga.getByRole("button", { name: "New Space" }).first().click();
  let dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Handbook");
  await dialog.getByRole("button", { name: /^Create/ }).click();
  await olga.getByRole("button", { name: "New Page" }).first().click();
  dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Title")).fill("Night Shift");
  await dialog.getByRole("button", { name: /^Create/ }).click();
  // The new page opens in the editor.
  await expect(olga.getByRole("button", { name: "Bold" })).toBeVisible();
  await shot(olga, "editor");
  // What reads the platform's modules is not offered.
  for (const name of ["Import Pages", "Git Sync", "Live Block"])
    await expect(olga.getByRole("button", { name })).toHaveCount(0);
  const page = (await call(olga, "/docs/search?q=night"))[0];
  if (!page) throw new Error("the page is not found by search");
  const saved = await call(olga, `/docs/pages/${page.pageId ?? page.id}`);
  await call(olga, `/docs/pages/${saved.id}`, "PUT", {
    title: saved.title,
    body: '# Rounds\n\nCheck the pumps.\n\n```live\nserver "x"\n```\n',
    baseRevision: saved.revision,
  });
  await olga.reload();
  await expect(olga.getByText("Check the pumps.")).toBeVisible();
  await shot(olga, "page");

  // Trash and Settings; another page of the tenant leaves Docs' address.
  await olga.getByRole("button", { name: "Trash", exact: true }).click();
  await expect(olga.getByText("The Trash Is Empty")).toBeVisible();
  await olga.getByRole("button", { name: "Settings", exact: true }).click();
  await expect(
    olga.getByRole("heading", { name: "Docs Settings" }),
  ).toBeVisible();
  await shot(olga, "settings");
  await go(olga, "Members");
  if (olga.url().includes("#docs")) throw new Error("the address stays Docs'");
  // A link opens the page wherever the person is.
  await olga.evaluate(() => (location.hash = "#docs/handbook/night-shift"));
  await expect(olga.getByText("Check the pumps.")).toBeVisible();

  const phone = await person({ width: 390, height: 844 });
  await phone.goto("/");
  await call(phone, "/auth/login", "POST", { username: "olga", password });
  await phone.goto("/#docs/handbook/night-shift");
  await phone.reload();
  await expect(phone.getByText("Check the pumps.")).toBeVisible();
  const wide = await phone.evaluate(
    () => document.documentElement.scrollWidth - innerWidth,
  );
  if (wide > 0) throw new Error(`the phone page is ${wide}px too wide`);
  await shot(phone, "phone");
  // The platform's own Docs show nothing of the tenant's.
  if ((await call(staff, "/docs/spaces")).length)
    throw new Error("the platform lists a tenant's space");
  if (errors.length) throw new Error(errors.join("\n"));
  console.log("Tenant Docs: all checks passed");
} finally {
  await browser.close();
}
