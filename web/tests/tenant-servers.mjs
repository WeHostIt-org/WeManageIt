import { execFileSync } from "node:child_process";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// Servers a tenant connects itself, the images it may pull and a Stack's
// newer versions (docs/TENANTS.md) against a real, disposable Core. Set
// WMI_BASE_URL, WMI_SETUP_TOKEN and WMI_DATABASE_URL, which stands in for a
// server that enrolled.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN, WMI_DATABASE_URL } = process.env;
if (!base || !WMI_SETUP_TOKEN || !WMI_DATABASE_URL)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({ path: `${shots}/servers-${name}.png`, fullPage: true });
const sql = (q) =>
  execFileSync("psql", [WMI_DATABASE_URL, "-qAtc", q]).toString().trim();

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
      const text = await r.text();
      if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
      return text ? JSON.parse(text) : null;
    },
    [path, method, body],
  );
const nav = (page) => page.getByRole("navigation", { name: "Tenant pages" });
const go = (page, name) =>
  nav(page)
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
  sql("UPDATE auth_settings SET public_url='https://core.example.com'");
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
  await go(olga, "Servers");
  await expect(olga.getByText("No Servers")).toBeVisible();
  await expect(
    olga.getByRole("button", { name: "Connect a Server" }),
  ).toHaveCount(0);

  // The platform allows it, on the tenant's page.
  await staff.goto("/#Tenants");
  await staff
    .getByRole("button", { name: /Northwind/ })
    .first()
    .click();
  await staff.getByRole("tab", { name: "Limits and Access" }).click();
  const own = staff.getByLabel("Servers of Its Own");
  await own.click();
  await expect(own).toBeChecked();
  const images = staff.getByLabel(
    fieldLabel("Images It May Pull, One per Line"),
  );
  await images.fill("library/*");
  await staff.getByRole("button", { name: "Save Addresses" }).click();
  await expect(
    staff.getByText("Write each registry as a host with an optional path"),
  ).toBeVisible();
  await images.fill("ghcr.io/acme/*\ndocker.io/library/*");
  await staff.getByRole("button", { name: "Save Addresses" }).click();
  await expect
    .poll(
      async () =>
        (await call(staff, `/tenants/${made.tenant.id}/limits`)).pullRegistries,
    )
    .toEqual(["ghcr.io/acme/*", "docker.io/library/*"]);
  await staff
    .getByLabel(fieldLabel("Outgoing Addresses It May Reach, One per Line"))
    .fill("*.slack.com");
  await staff.getByRole("button", { name: "Save Addresses" }).click();
  await expect
    .poll(
      async () =>
        (await call(staff, `/tenants/${made.tenant.id}/limits`)).egressHosts,
    )
    .toEqual(["*.slack.com"]);
  await expect(own).toBeEnabled();
  await shot(staff, "limits");

  // The first step names it now.
  await olga.goto("/");
  await expect(olga.getByText("Connect Your First Server")).toBeVisible();
  await go(olga, "Servers");
  await olga.getByRole("button", { name: "Connect a Server" }).click();
  await olga.getByLabel(fieldLabel("Server Name")).fill("web-1");
  await olga.getByRole("button", { name: "Create Install Command" }).click();
  await expect(olga.getByText("Run This on Your Server")).toBeVisible();
  const command = await olga
    .getByLabel("Install command", { exact: true })
    .inputValue();
  if (!/curl .*install\.sh/.test(command)) throw new Error(command);
  await shot(olga, "command");
  await olga.getByRole("button", { name: "Done" }).click();
  const waiting = olga.getByRole("list", {
    name: "Install commands not used yet",
  });
  await expect(waiting).toContainText("Waiting for web-1");

  // A server that enrolled for the tenant, with a Stack on it.
  const id =
    sql(`WITH e AS (INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),'web-1','agent://x','{}') RETURNING id),
   a AS (INSERT INTO agents(id,approved,for_tenant) SELECT id,true,${made.tenant.id} FROM e),
   n AS (INSERT INTO tenant_nodes(environment_id,mode,tenant_id) SELECT id,'dedicated',${made.tenant.id} FROM e) SELECT id FROM e`);
  await olga.route("**/api/tenant/stacks", (r) =>
    r.fulfill({
      json: [
        {
          id: "s1",
          serverId: id,
          serverName: "web-1",
          name: "shop",
          updated: "2026-12-29T10:00:00Z",
          version: 3,
          services: ["web", "cache", "own"],
        },
      ],
    }),
  );
  await olga.route("**/api/tenant/stacks/s1/versions", (r) =>
    r.fulfill({
      json: {
        version: 3,
        definition: "services: {}\n",
        images: [
          {
            service: "web",
            image: "ghcr.io/acme/web:1.0.0",
            state: "newer",
            target: "ghcr.io/acme/web:1.2.0",
            change: "minor",
            message: "",
          },
          {
            service: "cache",
            image: "redis:7",
            state: "current",
            target: "",
            change: "",
            message: "",
          },
          {
            service: "own",
            image: "registry.example.com/own:1",
            state: "unknown",
            target: "",
            change: "",
            message: "Not from a registry you may pull from",
          },
        ],
      },
    }),
  );
  let saved;
  await olga.route("**/api/tenant/stacks/s1", (r) => {
    saved = r.request().postDataJSON();
    return r.fulfill({
      json: { deployed: true, removedVolumes: [], keptVolumes: [] },
    });
  });
  await waiting.getByRole("button", { name: "Cancel web-1" }).click();
  await expect(waiting).toHaveCount(0);
  await go(olga, "Stacks");
  await expect(
    olga.getByText("ghcr.io/acme/*, docker.io/library/*"),
  ).toBeVisible();
  await olga.getByRole("button", { name: "Versions of shop" }).click();
  const table = olga.getByRole("dialog").getByRole("table");
  await expect(table).toContainText("ghcr.io/acme/web:1.2.0");
  await expect(table).toContainText("Not from a registry you may pull from");
  await shot(olga, "versions");
  const use = olga.getByRole("button", {
    name: "Use Newer Versions and Deploy",
  });
  if (await use.count()) {
    await use.click();
    await expect(
      olga.getByText("Moved shop to the newer versions"),
    ).toBeVisible();
    if (saved.version !== 3 || saved.definition !== "services: {}\n")
      throw new Error(JSON.stringify(saved));
  } else await olga.getByRole("button", { name: "Close" }).last().click();

  // Removing it takes its name.
  await go(olga, "Servers");
  await expect(olga.getByRole("row", { name: /web-1/ })).toContainText(
    "Your own",
  );
  await shot(olga, "list");
  await olga.getByRole("button", { name: "Remove Server web-1" }).click();
  const dialog = olga.getByRole("dialog");
  const remove = dialog.getByRole("button", { name: "Remove Server" });
  await expect(remove).toBeDisabled();
  await dialog.getByRole("textbox").fill("web-1");
  await remove.click();
  await expect(olga.getByText("No Servers")).toBeVisible();

  const phone = await olga.context().newPage();
  await phone.setViewportSize({ width: 390, height: 800 });
  await phone.goto("/");
  const over = await phone.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );
  if (over > 0) throw new Error(`the page is ${over}px too wide on a phone`);
  if (errors.length) throw new Error(errors.join("\n"));
  console.log("Tenant servers verified");
} finally {
  await browser.close();
}
