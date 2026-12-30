import { execFileSync } from "node:child_process";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's own roles and its groups (docs/TENANTS.md) against a real,
// disposable Core: making a role, inviting with it, and a group whose role
// holds on one server only. Set WMI_BASE_URL, WMI_SETUP_TOKEN and
// WMI_DATABASE_URL, which stands in for enrolling two servers.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN, WMI_DATABASE_URL } = process.env;
if (!base || !WMI_SETUP_TOKEN || !WMI_DATABASE_URL)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({ path: `${shots}/roles-${name}.png`, fullPage: true });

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
const wide = (page) =>
  page.evaluate(
    () =>
      document.documentElement.scrollWidth -
      document.documentElement.clientWidth,
  );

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
  for (const name of ["web-01", "db-01"])
    execFileSync("psql", [
      WMI_DATABASE_URL,
      "-qc",
      `WITH e AS (INSERT INTO environments(id,name,endpoint,tags) VALUES(gen_random_uuid(),'${name}','agent://x','{}') RETURNING id)
       INSERT INTO tenant_nodes(environment_id,mode,tenant_id) SELECT e.id,'dedicated',t.id FROM e,tenants t WHERE t.slug='northwind'`,
    ]);
  const join = async (token, username) => {
    const page = await person();
    await page.goto("/");
    const password = "a-long-enough-password";
    await call(page, "/tenancy/invitations/accept", "POST", {
      token,
      username,
      password,
    });
    await call(page, "/auth/login", "POST", { username, password });
    await page.goto("/");
    await expect(nav(page)).toBeVisible();
    return page;
  };
  const dana = await join(made.invitation.token, "dana");

  // A role of the tenant's own.
  await go(dana, "Roles");
  await expect(dana.getByText("No Roles of Your Own")).toBeVisible();
  await dana.getByRole("button", { name: "New Role" }).click();
  let dialog = dana.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Deployer");
  await dialog
    .getByLabel("Servers", { exact: false })
    .first()
    .selectOption("change");
  await dialog.getByLabel("Network", { exact: false }).selectOption("see");
  await shot(dana, "role-dialog");
  await dialog.getByRole("button", { name: "Save Role" }).click();
  const role = dana.getByRole("row", { name: /^Deployer/ });
  await expect(role).toContainText("Operator");
  await expect(role.getByRole("button", { name: /Remove/ })).toBeEnabled();
  // The same name again: the reason shows and the form stays.
  await dana.getByRole("button", { name: "New Role" }).click();
  await dialog.getByLabel("Name").fill("Deployer");
  await dialog.getByRole("button", { name: "Save Role" }).click();
  await expect(dialog.getByText("That name is taken")).toBeVisible();
  await dialog.getByRole("button", { name: "Cancel" }).click();
  await shot(dana, "roles");

  // Invited with it, a member sees what it opens and no more.
  await go(dana, "Invitations");
  await dana.getByRole("button", { name: "Invite Someone" }).first().click();
  dialog = dana.getByRole("dialog");
  await dialog.getByLabel("Role").selectOption({ label: "Deployer" });
  await dialog.getByRole("button", { name: "Cancel" }).click();
  const { roles } = await call(dana, "/tenant/roles");
  const invite = async (role) =>
    (await call(dana, "/tenant/invitations", "POST", { role, days: 1 })).token;
  const dee = await join(await invite(roles[0].id), "dee");
  await expect(nav(dee).getByRole("button", { name: "Servers" })).toBeVisible();
  for (const hidden of ["Secrets", "Errors", "Logs", "Roles", "Groups"])
    await expect(
      nav(dee).getByRole("button", { name: hidden, exact: true }),
    ).toHaveCount(0);
  await expect(dee.getByText("Deployer").first()).toBeVisible();

  // A group: Operator on one server, for a member who otherwise looks.
  const vic = await join(await invite("viewer"), "vic");
  await dana.goto("/");
  await go(dana, "Groups");
  await dana.getByRole("button", { name: "New Group" }).click();
  dialog = dana.getByRole("dialog");
  await dialog.getByLabel("Name").fill("Web Team");
  await dialog.getByLabel("Applies to").selectOption("some");
  await dialog.getByLabel("web-01").check();
  await dialog.getByLabel("vic").check();
  await shot(dana, "group-dialog");
  await dialog.getByRole("button", { name: "Save Group" }).click();
  const group = dana.getByRole("row", { name: /^Web Team/ });
  await expect(group).toContainText("Operator");
  await expect(group).toContainText("web-01");
  await expect(group).toContainText("1 added here");
  await shot(dana, "groups");
  const seen = await call(vic, "/tenant/servers");
  const change = Object.fromEntries(seen.map((s) => [s.name, s.canChange]));
  if (!change["web-01"] || change["db-01"] !== false)
    throw new Error("vic may change: " + JSON.stringify(change));

  // The role is in use, so it cannot go; the group can, and with it what
  // it gave.
  await go(dana, "Roles");
  await expect(
    dana.getByRole("button", { name: "Remove Deployer" }),
  ).toBeDisabled();
  await go(dana, "Members");
  await expect(dana.getByRole("row", { name: /dee/ })).toContainText(
    "Deployer",
  );
  await shot(dana, "members");
  await go(dana, "Groups");
  await dana.getByRole("button", { name: "Remove Web Team" }).click();
  await dana.getByRole("button", { name: "Remove Group" }).click();
  await expect(dana.getByText("No Groups")).toBeVisible();
  if ((await call(vic, "/tenant/servers")).some((s) => s.canChange))
    throw new Error("the group's role outlived it");

  // The address for AI tools, and the platform's administrator keys marked.
  await go(dana, "API Keys");
  await expect(dana.getByLabel("MCP address")).toHaveValue(/\/api\/mcp$/);
  await shot(dana, "keys");
  await call(staff, "/me/api-keys", "POST", {
    name: "Backups",
    role: "admin",
    days: 1,
  });
  await staff.goto("/");
  await staff.getByRole("button", { name: /alex/ }).first().click();
  await staff.getByText("Sign-In and Security").first().click();
  await expect(
    staff.getByText("Platform Admin", { exact: true }),
  ).toBeVisible();
  await shot(staff, "admin-key");
  await go(dana, "Groups");

  // On a phone.
  await dana.setViewportSize({ width: 390, height: 844 });
  if ((await wide(dana)) > 0) throw new Error("wider than a phone");
  await dana.getByRole("button", { name: "New Group" }).click();
  if ((await wide(dana)) > 0) throw new Error("the dialog is too wide");
  await shot(dana, "phone");
  if (errors.length) throw new Error("page errors: " + errors.join("; "));
  console.log("tenant roles and groups: ok");
} catch (e) {
  const pages = browser.contexts().flatMap((c) => c.pages());
  if (process.env.WMI_FAILURE_SCREENSHOT)
    await pages[1]
      ?.screenshot({ path: process.env.WMI_FAILURE_SCREENSHOT })
      .catch(() => {});
  throw e;
} finally {
  await browser.close();
}
