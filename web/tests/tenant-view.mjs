import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// What a tenant's members see (docs/TENANTS.md) against a real, disposable
// Core: the sidebar of pages, on a phone too; the security policy; support
// access that waits for approval; and the metrics page. Set WMI_BASE_URL and
// WMI_SETUP_TOKEN. Only the metric samples are the test's own: no server is
// enrolled here (the query and its isolation have server tests).
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
if (!base || !process.env.WMI_SETUP_TOKEN)
  throw new Error("Set WMI_BASE_URL and WMI_SETUP_TOKEN");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({ path: `${shots}/tenant-${name}.png`, fullPage: true });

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
  await first("Setup token").fill(process.env.WMI_SETUP_TOKEN);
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
  const dana = await person();
  await dana.goto("/");
  await call(dana, "/tenancy/invitations/accept", "POST", {
    token: made.invitation.token,
    username: "dana",
    password: "a-long-enough-password",
  });
  await call(dana, "/auth/login", "POST", {
    username: "dana",
    password: "a-long-enough-password",
  });
  await dana.goto("/");

  // Every page is in the sidebar, in its group, and opens under its name.
  await expect(nav(dana)).toBeVisible();
  for (const g of [
    "Home",
    "Infrastructure",
    "Observe",
    "People & Access",
    "Settings",
  ])
    await expect(nav(dana).getByRole("group", { name: g })).toBeVisible();
  await expect(dana.getByRole("heading", { level: 1 })).toHaveText("Northwind");
  await shot(dana, "overview");
  const pages = await nav(dana).getByRole("button").allTextContents();
  const repeated = [];
  for (const raw of pages) {
    const name = raw.replace(/[\d,]+$/, "");
    await nav(dana)
      .getByRole("button", { name: new RegExp("^" + name) })
      .click();
    await expect(nav(dana).locator("[aria-current=page]")).toContainText(name);
    if (!["Overview", "Welcome"].includes(name))
      await expect(dana.getByRole("heading", { level: 1 }).first()).toHaveText(
        name,
      );
    if ((await wide(dana)) > 0)
      throw new Error(`${name} is wider than the window`);
    // A panel that repeats the page's name says it to screen readers only.
    const twice = await dana
      .locator("main h2:not(.sr-only)")
      .filter({ hasText: new RegExp(`^${name}$`) })
      .count();
    if (twice && name !== "Overview") repeated.push(name);
  }

  if (repeated.length) throw new Error("written twice: " + repeated);

  // The security policy.
  await go(dana, "Security Policy");
  await dana
    .getByLabel(fieldLabel("Shortest password (characters)"))
    .fill("11");
  await dana.getByRole("button", { name: "Save Policy" }).click();
  await expect(
    dana.getByText("Use a shortest password of 12 to 64"),
  ).toBeVisible();
  await dana.getByLabel(fieldLabel("Shortest password (characters)")).fill("0");
  await dana
    .getByLabel(fieldLabel("Longest API key lifetime (days)"))
    .fill("90");
  await dana.getByLabel("Support Access Needs Our Approval").check();
  await dana.getByRole("button", { name: "Save Policy" }).click();
  await expect(dana.getByText("Saved. It applies")).toBeVisible();
  const saved = await call(dana, "/tenant/policy");
  if (saved.keyDays !== 90 || !saved.supportApproval)
    throw new Error("the policy was not saved: " + JSON.stringify(saved));

  // Support asks; the owner sees it on every page and approves.
  await staff.goto("/#Tenants");
  await staff.getByRole("button", { name: "Northwind" }).first().click();
  await staff.getByRole("button", { name: "Support Access" }).click();
  await staff
    .getByLabel(fieldLabel("Reason"))
    .fill("Ticket 4821, restarts at night");
  await staff.getByRole("button", { name: "Enter Tenant" }).click();
  await expect(
    staff.getByText("Northwind approves support access itself."),
  ).toBeVisible();
  await shot(staff, "support-asked");
  await dana.reload();
  await expect(dana.getByText("asks for support access.")).toBeVisible();
  await go(dana, "Members");
  await expect(dana.getByText("asks for support access.")).toBeVisible();
  await dana.getByRole("button", { name: "Details" }).click();
  await expect(dana.getByRole("heading", { level: 1 })).toHaveText(
    "Security Policy",
  );
  await shot(dana, "policy");
  await dana
    .locator(".tenancy-banner")
    .getByRole("button", { name: "Approve" })
    .click();
  await expect(dana.getByText("asks for support access.")).toHaveCount(0);
  await expect(dana.getByText("Approved by dana")).toBeVisible();
  await call(staff, "/tenancy/switch", "POST", { tenant: "northwind" });
  await staff.goto("/");
  await expect(
    staff.getByText("Support access, read-only, until"),
  ).toBeVisible();
  await expect(
    nav(staff).getByRole("button", { name: "Your Account" }),
  ).toHaveCount(0);
  await dana.getByRole("button", { name: "End", exact: true }).click();
  await dana.getByRole("button", { name: "End Access" }).click();
  await expect(
    dana.getByText("Nobody from the platform can look"),
  ).toBeVisible();

  // Metrics: the tenant's containers by their own names.
  await go(dana, "Metrics");
  await expect(dana.getByText("None of your containers ran")).toBeVisible();
  const asked = [];
  await dana.route("**/api/tenant/metrics?*", (route) => {
    const q = new URL(route.request().url()).searchParams;
    asked.push(q.get("from"));
    const now = Date.now();
    return route.fulfill({
      json: {
        series: ["web", "api", "worker", "cache", "queue", "mail"].map(
          (n, k) => ({
            labels: { name: `t${made.tenant.id}-${n}`, wmi_environment: "s1" },
            points: Array.from({ length: 60 }, (_, i) => [
              now - (60 - i) * 60_000,
              10 * (6 - k) + 4 * Math.sin(i / 5 + k),
            ]),
          }),
        ),
      },
    });
  });
  await dana
    .getByLabel(fieldLabel("Range"))
    .selectOption({ label: "Last Hour" });
  await expect(
    dana.getByRole("heading", { name: "Network Received" }),
  ).toBeVisible();
  await expect(
    dana.getByText("1 quieter container is not drawn.").first(),
  ).toBeVisible();
  await expect(dana.getByText(/^web · now/).first()).toBeVisible();
  if (asked.length !== 4 || asked.some((a) => a !== "now-1h"))
    throw new Error("asked for " + asked);
  const strokes = await dana
    .locator(".tenancy-metrics section")
    .first()
    .locator(".chart-line")
    .evaluateAll((all) =>
      all.map((l) => {
        const c = getComputedStyle(l);
        return c.stroke + "/" + c.strokeDasharray;
      }),
    );
  if (
    strokes.length !== 5 ||
    new Set(strokes).size !== 5 ||
    strokes.some((s) => s.startsWith("none"))
  )
    throw new Error("the five lines cannot be told apart: " + strokes);
  await shot(dana, "metrics");

  // On a phone the pages open from a button.
  await dana.setViewportSize({ width: 390, height: 844 });
  await expect(nav(dana)).toBeHidden();
  await shot(dana, "metrics-phone");
  await dana.getByRole("button", { name: "Pages", exact: true }).click();
  await expect(nav(dana)).toBeVisible();
  await shot(dana, "phone-menu");
  await go(dana, "Security Policy");
  await expect(nav(dana)).toBeHidden();
  await expect(dana.getByRole("heading", { level: 1 })).toHaveText(
    "Security Policy",
  );
  if ((await wide(dana)) > 0) throw new Error("the policy overflows a phone");
  if (errors.length) throw new Error("page errors: " + errors.join("; "));
  console.log("tenant view: all checks passed");
} finally {
  await browser.close();
}
