import { createHmac } from "node:crypto";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's Flows page (docs/FLOWS.md, "Inside a Tenant") against a real,
// disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN.
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-flows-${name}.png`,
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
  // Nothing the page asks for is closed in a tenant.
  page.on("response", (r) => {
    if (page.inTenant && r.status() >= 400 && r.url().includes("/api/"))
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
      if (!r.ok) throw new Error(`${path}: ${r.status} ${await r.text()}`);
      return r.json();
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

  olga.inTenant = vera.inTenant = true;
  await go(olga, "Flows");
  await expect(olga.getByText("No Flows yet.")).toBeVisible();
  await expect(
    olga.getByRole("button", { name: "New Flow options" }),
  ).toHaveCount(0);

  // A Flow made in the Builder, from the nodes a tenant has.
  await olga.getByRole("button", { name: "New Flow" }).first().click();
  await expect(olga.getByText("Build with AI")).toHaveCount(0);
  await expect(olga.getByRole("tab", { name: "Evaluations" })).toHaveCount(0);
  await olga.getByLabel(fieldLabel("Name")).first().fill("Hello");
  await olga.getByRole("button", { name: "Create", exact: true }).click();
  await expect(olga.getByText("Version 1")).toBeVisible();
  const types = (await call(olga, "/flows/node-types")).map((t) => t.type);
  expect(types).toContain("tenant.workload");
  expect(types).not.toContain("wmi.action");

  // A webhook: its address and signing secret are on the node.
  const node = (id, name, type, x, parameters = {}) => ({
    id,
    name,
    type,
    typeVersion: 1,
    position: [x, 0],
    parameters,
    settings: {},
  });
  const edge = (id, source, target) => ({
    id,
    source,
    sourceHandle: "main",
    target,
    targetHandle: "main",
  });
  const flow = await call(olga, "/flows", "POST", {
    name: "New Order",
    kind: "graph",
    graph: {
      nodes: [
        node("hook", "Order Received", "trigger.webhook", 0, {
          path: "/orders",
          method: "POST",
          auth: "signature",
          respond: "respondNode",
        }),
        node("say", "Say Thanks", "core.code", 260, {
          code: "return {thanks: $json.body.name};",
        }),
        node("reply", "Reply", "core.respond", 520, { status: 200 }),
      ],
      edges: [edge("a", "hook", "say"), edge("b", "say", "reply")],
    },
  });
  await olga.reload();
  await go(olga, "Flows");
  await olga.getByRole("button", { name: /^New Order/ }).click();
  await shot(olga, "builder");
  await olga.locator(".bn-node", { hasText: "Order Received" }).dblclick();
  await expect(olga.getByText(`${base}/r/t/northwind/orders`)).toBeVisible();
  await expect(
    olga.getByText("Requests are refused until there is a signing secret."),
  ).toBeVisible();
  await olga.getByRole("button", { name: "Make Signing Secret" }).click();
  const secret = await olga.locator("code", { hasText: /^whsec_/ }).innerText();
  await shot(olga, "webhook");
  const body = JSON.stringify({ name: "Ada" });
  const ts = String(Math.floor(Date.now() / 1000));
  const sent = await fetch(`${base}/r/t/northwind/orders`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-WMI-Timestamp": ts,
      "X-WMI-Delivery": "order-0001",
      "X-WMI-Signature":
        "sha256=" +
        createHmac("sha256", secret)
          .update(`${ts}.order-0001.POST./r/t/northwind/orders.${body}`)
          .digest("hex"),
    },
    body,
  });
  expect(sent.status).toBe(200);
  expect(await sent.json()).toEqual({ thanks: "Ada" });

  // The run is there, with what each node did.
  await olga.keyboard.press("Escape");
  await olga.getByRole("tab", { name: "Executions" }).click();
  await expect(olga.getByText("Say Thanks").first()).toBeVisible();
  await expect(
    olga.getByRole("link", { name: "Open in Executions" }),
  ).toHaveCount(0);
  await shot(olga, "executions");
  await olga.getByRole("tab", { name: "Settings" }).click();
  await expect(olga.getByLabel(fieldLabel("Error Flow"))).toBeVisible();
  await shot(olga, "settings");
  await olga.getByRole("tab", { name: "Versions" }).click();
  await expect(
    olga.getByRole("table", { name: "Flow versions" }),
  ).toBeVisible();

  // A Viewer reads them, on a phone too, and changes nothing.
  await vera.goto("/#Flows");
  await vera.getByRole("button", { name: /^New Order/ }).click();
  await expect(vera.getByText("Read Only")).toBeVisible();
  await expect(vera.getByRole("button", { name: "New Flow" })).toHaveCount(0);
  await shot(vera, "phone");
  expect(
    await vera.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);

  // The platform's own page shows none of it.
  expect((await call(staff, "/flows")).map((f) => f.id)).not.toContain(flow.id);
  expect(errors).toEqual([]);
  console.log("tenant flows: ok");
} finally {
  await browser.close();
}
