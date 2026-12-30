import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's own on-call and incidents (docs/INCIDENTS.md) against a real,
// disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-oncall-${name}.png`,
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
      /\/api\/(incident|oncall|escalation|me\/(oncall|contact|notification)|tenant\/|users|iam|alerters|changes|runbook)/.test(
        r.url(),
      )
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
const tab = (page, name) =>
  page
    .getByRole("tablist", { name: "On-Call" })
    .getByRole("tab", { name })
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

  // An empty page says what a schedule and a policy are for.
  await go(olga, "On-Call");
  await expect(olga.getByText("No incidents yet.")).toBeVisible();
  await expect(olga.getByText("Nobody on call")).toBeVisible();
  await shot(olga, "empty");

  // A schedule with the tenant's members.
  await tab(olga, "Schedules");
  await olga.getByRole("button", { name: "New Schedule" }).first().click();
  let dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Primary");
  await dialog.getByLabel("olga").check();
  await dialog.getByLabel("vera").check();
  await expect(dialog.getByLabel("alex")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(
    olga.getByRole("heading", { name: "Next Two Weeks" }),
  ).toBeVisible();
  await shot(olga, "schedules");
  await olga.getByRole("button", { name: "Edit" }).click();
  dialog = olga.getByRole("dialog");
  await dialog.getByLabel("Rotation").selectOption("daily");
  await dialog.getByRole("button", { name: "Save" }).click();
  await expect(dialog).toHaveCount(0);

  // A policy pages it, without what only the platform has.
  await tab(olga, "Escalation");
  await olga.getByRole("button", { name: "New Policy" }).click();
  dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Shop");
  await expect(
    dialog.getByLabel("Step 1, target 1: who").locator("option"),
  ).toHaveText([
    "On Call Now",
    "Next On Call",
    "Person",
    "Everyone in a Group",
  ]);
  await dialog
    .getByLabel("Step 1, target 1: which")
    .selectOption({ label: "Primary" });
  await dialog.getByRole("button", { name: "Create" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(
    olga.getByText("If nobody acknowledges, Owners and Admins are told."),
  ).toBeVisible();
  await shot(olga, "escalation");

  // An integration that pages the policy, and an SMS service.
  await tab(olga, "Set Up");
  await olga.getByLabel("Name", { exact: true }).fill("Grafana");
  await olga.getByLabel("Format").selectOption("generic");
  await olga
    .getByLabel("Escalation policy", { exact: true })
    .selectOption({ label: "Shop" });
  await olga.getByRole("button", { name: "Add", exact: true }).click();
  const token = (
    await olga.getByText("Authorization: Token").textContent()
  ).match(/wmi_inc_[\w-]+/)[0];
  await olga.getByRole("button", { name: "Add Provider" }).click();
  dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).fill("Texts");
  await dialog.getByLabel("Service").selectOption({ label: "Twilio SMS" });
  await shot(olga, "provider");
  await dialog
    .getByLabel(fieldLabel("Account SID"))
    .fill("AC" + "0".repeat(32));
  await dialog.getByLabel(fieldLabel("Auth token")).fill("not-a-real-token");
  await dialog.getByLabel(fieldLabel("From")).fill("+15555550100");
  await dialog.getByRole("button", { name: "Add" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(olga.getByText("Texts")).toBeVisible();
  await expect(olga.getByLabel(/Private hosts/)).toHaveCount(0);
  await shot(olga, "setup");

  // An event opens an incident; the overview shows it on its own.
  await tab(olga, "Overview");
  await expect(olga.getByText("At Once")).toBeVisible();
  const [hook] = await call(olga, "/incident-integrations");
  const sent = await fetch(`${base}/hooks/incidents/events/${hook.id}`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: "Token " + token,
    },
    body: JSON.stringify({ title: "Checkout is slow", severity: "critical" }),
  });
  expect(sent.status).toBe(202);
  const row = olga.getByRole("link", { name: /Checkout is slow/ });
  await expect(row).toBeVisible();
  await shot(olga, "overview");
  await row.click();
  await expect(
    olga.getByRole("heading", { name: /INC-\d+: Checkout is slow/ }),
  ).toBeVisible();
  await expect(olga.getByRole("tab", { name: "Proposals" })).toHaveCount(0);
  await olga.getByRole("button", { name: "Acknowledge" }).click();
  await expect(
    olga.getByRole("button", { name: "Investigating" }),
  ).toBeVisible();
  await shot(olga, "incident");
  // Choosing the page again leads back to its first tab.
  await go(olga, "On-Call");
  await expect(olga.getByText("If Nobody Answers")).toBeVisible();

  // Reports and one's own page.
  await tab(olga, "Reports");
  await expect(olga.getByText("On-Call Load")).toBeVisible();
  await expect(olga.locator('option[value="team"]')).toHaveCount(0);
  await tab(olga, "You");
  await expect(olga.getByText("Contact Methods").first()).toBeVisible();
  await shot(olga, "you");

  // A Viewer reads it, on a phone, and has no buttons that change it.
  await vera.goto("/#On-call");
  await expect(vera.getByRole("button", { name: "Primary" })).toBeVisible();
  for (const name of ["New Schedule", "Edit", "Page On-Call"])
    await expect(vera.getByRole("button", { name })).toHaveCount(0);
  await expect(vera.getByRole("tab", { name: "Set Up" })).toHaveCount(0);
  await tab(vera, "Overview");
  await expect(
    vera.getByRole("link", { name: /Checkout is slow/ }),
  ).toBeVisible();
  await expect(vera.getByRole("button", { name: "New Incident" })).toHaveCount(
    0,
  );
  await shot(vera, "phone");
  expect(
    await vera.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);

  expect(errors).toEqual([]);
  console.log("tenant-oncall: all checks passed");
} finally {
  await browser.close();
}
