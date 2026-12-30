import { gzipSync } from "node:zlib";

import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's Plugins page (docs/PLUGINS.md, "Plugins Inside Tenants") against a real,
// disposable Core. Set WMI_BASE_URL and WMI_SETUP_TOKEN;
// Core needs Deno (DENO_BIN).
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN } = process.env;
if (!base || !WMI_SETUP_TOKEN)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-plugins-${name}.png`,
    fullPage: true,
  });

// pack makes a .wmip bundle: a gzipped tar of the plugin's files.
const pack = (files) => {
  const parts = [];
  for (const [name, text] of Object.entries(files).sort()) {
    const body = Buffer.from(text),
      head = Buffer.alloc(512);
    head.write(name, 0);
    head.write("0000644\0", 100);
    head.write("0000000\0", 108);
    head.write("0000000\0", 116);
    head.write(body.length.toString(8).padStart(11, "0") + "\0", 124);
    head.write("00000000000\0", 136);
    head.write("        0ustar\x0000", 148);
    const sum = head.reduce((a, b) => a + b, 0);
    head.write(sum.toString(8).padStart(6, "0") + "\0 ", 148);
    parts.push(head, body, Buffer.alloc((512 - (body.length % 512)) % 512));
  }
  return gzipSync(Buffer.concat([...parts, Buffer.alloc(1024)]));
};
const code = `
const rows = async (ctx) => (await ctx.store.get("rows"))?.value ?? [ctx.tenant.slug + ".example"];
export const list = async (_i, ctx) => ctx.scope ? [{ name: ctx.scope.name }] : (await rows(ctx)).map((name) => ({ name }));
export const add = async (i, ctx) => { await ctx.store.put("rows", [...await rows(ctx), i.record]); };
export const things = async (_i, ctx) => [{ id: ctx.scope.id, name: ctx.scope.name, about: "Web shop", state: "running", memory: { value: 3, max: 4, text: "3 of 4 GB" }, address: "shop.example.com" }];
export const thing = async (i) => ({ address: "shop.example.com", disk: { value: 95, max: 100, text: "95 of 100 GB" }, id: i.id });
export const copies = async () => [{ name: "Nightly" }];
export const restart = async (i, ctx) => { await ctx.store.put("restarted", i.id); return { message: "Restarted" }; };
export const scopes = () => [{ id: "a", name: "Northwind Shop" }, { id: "b", name: "Southwind Shop" }];
`;
// Cards that open as pages, for tenants only.
const restart = {
  label: "Restart",
  handler: "restart",
  confirm: "Restart {name}?",
};
const cards = {
  id: "shops",
  label: "Shops",
  tenantsOnly: true,
  sections: [
    {
      type: "table",
      title: "Shops",
      source: "things",
      card: { title: "name", text: "about", status: "state" },
      refresh: 60,
      columns: [
        { key: "name", label: "Name" },
        { key: "about", label: "About" },
        { key: "state", label: "State", format: "status" },
        { key: "address", label: "Address" },
        { key: "memory", label: "Memory", format: "meter" },
      ],
      actions: [restart],
      detail: {
        title: "{name}",
        page: true,
        bind: { id: "id" },
        sections: [
          {
            type: "facts",
            title: "Details",
            source: "thing",
            items: [
              { key: "address", label: "Address" },
              { key: "disk", label: "Disk", format: "meter" },
            ],
          },
          {
            type: "table",
            tab: "Copies",
            title: "Copies",
            source: "copies",
            columns: [{ key: "name", label: "Name" }],
          },
        ],
      },
    },
  ],
};
const plugin = (mode) => ({
  id: `dev.example.${mode}`,
  name: mode === "scoped" ? "Checks" : "Name Records",
  version: "1.0.0",
  publisher: "Example",
  summary:
    mode === "scoped"
      ? "Shows whether your services answer."
      : "Lists and adds the records of your domain.",
  category: "cloud",
  license: "MIT",
  api: 24,
  tenancy: { mode },
  egress: ["{url}"],
  connection: {
    multiple: true,
    fields: [
      { id: "url", label: "Address", type: "url", required: true },
      { id: "token", label: "Token", type: "secret" },
    ],
    ...(mode === "scoped"
      ? { scopes: { label: "Services", source: "scopes" } }
      : {}),
  },
  handlers: {
    list: { file: "h.ts", export: "list", mode: "read", tenantRole: "viewer" },
    add: {
      file: "h.ts",
      export: "add",
      mode: "write",
      label: "Add Record",
      tenantRole: "operator",
    },
    scopes: { file: "h.ts", export: "scopes", mode: "read" },
    ...(mode === "scoped"
      ? {
          things: {
            file: "h.ts",
            export: "things",
            mode: "read",
            tenantRole: "viewer",
          },
          thing: {
            file: "h.ts",
            export: "thing",
            mode: "read",
            tenantRole: "viewer",
          },
          copies: {
            file: "h.ts",
            export: "copies",
            mode: "read",
            tenantRole: "viewer",
          },
          restart: {
            file: "h.ts",
            export: "restart",
            mode: "write",
            label: "Restart",
            tenantRole: "operator",
          },
        }
      : {}),
  },
  page: {
    title: mode === "scoped" ? "Checks" : "Name Records",
    tabs: [
      ...(mode === "scoped" ? [cards] : []),
      {
        id: "all",
        label: "All",
        sections: [
          {
            type: "table",
            title: mode === "scoped" ? "Services" : "Records",
            source: "list",
            columns: [{ key: "name", label: "Name" }],
            toolbar: [
              {
                label: "Add Record",
                handler: "add",
                fields: [
                  {
                    id: "record",
                    label: "Record",
                    type: "text",
                    required: true,
                  },
                ],
              },
            ],
          },
        ],
      },
    ],
  },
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
  // Two small plugins, installed as an administrator uploads one.
  const install = async (manifest) => {
    const packed = pack({
      "plugin.json": JSON.stringify(manifest),
      "h.ts": code,
    });
    const offer = await staff.evaluate(async (b64) => {
      const r = await fetch("/api/plugins/uploads", {
        method: "POST",
        headers: {
          "Content-Type": "application/octet-stream",
          "X-WMI-Request": "1",
        },
        body: Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)),
      });
      if (!r.ok) throw new Error(await r.text());
      return r.json();
    }, packed.toString("base64"));
    let job = await call(staff, "/plugins/install", "POST", {
      source: offer.source,
      id: manifest.id,
      version: manifest.version,
      digest: offer.digest,
      grants: offer.grants,
    });
    await expect
      .poll(async () => (job = await call(staff, `/jobs/${job.id}`)).state, {
        timeout: 20_000,
      })
      .toBe("succeeded");
  };
  await install(plugin("instanced"));
  await install(plugin("scoped"));

  // Nothing is on yet.
  await go(olga, "Plugins");
  await expect(olga.getByText("has not turned on any plugin")).toBeVisible();

  // The administrator turns them on from the tenant's page.
  const limits = async () => {
    await staff.goto("/#Tenants");
    await staff.reload();
    await staff
      .getByRole("button", { name: /Northwind/ })
      .first()
      .click();
    await staff.getByRole("tab", { name: /Limits|Access|Quota/ }).click();
  };
  await limits();
  const table = staff.getByRole("table", { name: "Plugins" });
  await table.scrollIntoViewIfNeeded();
  await staff.getByRole("button", { name: "Turn on Name Records" }).click();
  await expect(
    staff.getByRole("button", { name: "Turn off Name Records" }),
  ).toBeVisible();
  await staff
    .getByRole("button", { name: "Choose what Northwind gets of Checks" })
    .click();
  await expect(staff.getByText("has none yet")).toBeVisible();
  await staff.keyboard.press("Escape");
  const made2 = await call(
    staff,
    "/plugins/dev.example.scoped/connections",
    "POST",
    {
      name: "Main",
      values: { url: "https://status.example.com", token: "platform" },
    },
  );
  await call(
    staff,
    `/plugins/dev.example.scoped/connections/${made2.id}/scopes/refresh`,
    "POST",
  );
  await limits();
  await staff
    .getByRole("button", { name: "Choose what Northwind gets of Checks" })
    .click();
  await staff.getByLabel(/Northwind Shop/).check();
  await shot(staff, "choose");
  await staff.getByRole("button", { name: "Save", exact: true }).click();
  await expect(table.getByText("1 given")).toBeVisible();
  await shot(staff, "access");

  // The owner connects one with the tenant's own settings.
  await olga.reload();
  await go(olga, "Plugins");
  await expect(
    olga.getByRole("button", { name: /Name Records/ }),
  ).toContainText("Not connected");
  await shot(olga, "list");
  await olga.getByRole("button", { name: /Name Records/ }).click();
  await olga.getByRole("button", { name: "Add Connection" }).last().click();
  const dialog = olga.getByRole("dialog");
  await dialog.getByLabel(fieldLabel("Name")).first().fill("Ours");
  await dialog.getByLabel(/^Address/).fill("https://dns.example.com");
  await dialog.getByLabel(/^Token/).fill("northwind");
  await dialog.getByRole("button", { name: "Save", exact: true }).click();
  await expect(
    dialog.getByText("Saved", { exact: false }).first(),
  ).toBeVisible();
  await dialog.getByRole("button", { name: "Close" }).last().click();
  await expect(
    olga.getByText("northwind.example", { exact: true }),
  ).toBeVisible();
  await olga.getByRole("button", { name: "Add Record" }).click();
  await olga.getByRole("textbox", { name: /^Record/ }).fill("shop.example");
  await olga
    .getByRole("dialog")
    .getByRole("button", { name: "Add Record" })
    .click();
  await expect(olga.getByText("shop.example", { exact: true })).toBeVisible();
  await shot(olga, "page");
  await olga
    .getByRole("navigation", { name: "Breadcrumb" })
    .getByRole("button", { name: "Plugins" })
    .click();
  await expect(
    olga.getByRole("button", { name: /Name Records/ }),
  ).toContainText("1 connection");

  // The shared one shows its own part only, with nothing to set up.
  await olga.getByRole("button", { name: /Checks/ }).click();
  // Its cards say how each is, and open as a page with tabs.
  await expect(olga.getByText("3 of 4 GB")).toBeVisible();
  await shot(olga, "cards");
  await olga.getByRole("button", { name: /Open/ }).first().click();
  await expect(olga.getByText("95 of 100 GB")).toBeVisible();
  await shot(olga, "thing");
  await olga.getByRole("button", { name: "Restart" }).click();
  await olga
    .getByRole("dialog")
    .getByRole("button", { name: "Restart" })
    .click();
  await expect(olga.getByText("Restarted").first()).toBeVisible();
  await olga.getByRole("tab", { name: "Copies" }).click();
  await expect(olga.getByText("Nightly")).toBeVisible();
  await olga.getByRole("button", { name: "Shops", exact: true }).click();
  await expect(olga.getByText("3 of 4 GB")).toBeVisible();
  await olga.getByRole("tab", { name: "All" }).click();
  await expect(
    olga.getByRole("rowheader", { name: "Northwind Shop" }),
  ).toBeVisible();
  await expect(
    olga.getByRole("button", { name: "Add Connection" }),
  ).toHaveCount(0);

  // A Viewer reads, on a phone too, and has nothing that changes it.
  await vera.goto("/#tenant/plugins?plugin=dev.example.instanced");
  await expect(vera.getByText("shop.example")).toBeVisible();
  await expect(
    vera.getByRole("button", { name: /^(Add|Connection)/ }),
  ).toHaveCount(0);
  await shot(vera, "phone");
  await vera.goto("/#tenant/plugins?plugin=dev.example.scoped");
  await expect(vera.getByText("3 of 4 GB")).toBeVisible();
  await expect(vera.getByRole("button", { name: "Restart" })).toHaveCount(0);
  await shot(vera, "phone-cards");
  expect(
    await vera.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await vera.goto("/#tenant/plugins");
  await expect(
    vera.getByRole("button", { name: /Name Records/ }),
  ).toBeVisible();
  await shot(vera, "phone-list");

  // The platform's page of the plugin has no connection.
  expect(
    await call(staff, "/plugins/dev.example.instanced/connections"),
  ).toEqual([]);
  expect(errors).toEqual([]);
  console.log("tenant plugins: ok");
} finally {
  await browser.close();
}
