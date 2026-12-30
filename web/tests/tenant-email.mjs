import { execFileSync } from "node:child_process";
import { createServer } from "node:net";
import { chromium, expect } from "@playwright/test";
import { createWorkspace, fieldLabel } from "./support.mjs";

// A tenant's Email page (docs/TENANTS.md, "Email") against
// a real, disposable Core. Set WMI_BASE_URL,
// WMI_SETUP_TOKEN and WMI_DATABASE_URL (Core's, for its public address).
const base = process.env.WMI_BASE_URL?.replace(/\/$/, "");
const { WMI_SETUP_TOKEN, WMI_DATABASE_URL } = process.env;
if (!base || !WMI_SETUP_TOKEN || !WMI_DATABASE_URL)
  throw new Error("Set the environment this test's header names");
const shots = process.env.WMI_SCREENSHOT_DIR;
const shot = async (page, name) =>
  shots &&
  page.screenshot({
    path: `${shots}/tenant-email-${name}.png`,
    fullPage: true,
  });

// A plain mail server on this computer.
const mails = [];
const smtp = createServer((c) => {
  let data = false,
    text = "";
  c.on("error", () => {});
  c.write("220 test ESMTP\r\n");
  c.on("data", (chunk) => {
    text += chunk;
    for (;;) {
      if (data) {
        const end = text.indexOf("\r\n.\r\n");
        if (end < 0) return;
        mails.push(text.slice(0, end));
        text = text.slice(end + 5);
        data = false;
        c.write("250 queued\r\n");
        continue;
      }
      const at = text.indexOf("\r\n");
      if (at < 0) return;
      const cmd = text.slice(0, at).toUpperCase();
      text = text.slice(at + 2);
      if (cmd === "DATA") {
        data = true;
        c.write("354 go\r\n");
      } else c.write(cmd === "QUIT" ? "221 bye\r\n" : "250 ok\r\n");
    }
  });
});
await new Promise((done) => smtp.listen(0, "127.0.0.1", done));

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
    else if (r.status() >= 400 && /\/api\/(tenant)\b/.test(r.url()))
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

  // Without a mail server the page says so, and nothing can be tested.
  await go(olga, "Email");
  await expect(olga.getByText("no mail server set up")).toBeVisible();
  await expect(
    olga.getByRole("button", { name: "Send me a test Invitation" }),
  ).toBeDisabled();
  const mail = await call(staff, "/authentication/mail");
  await call(staff, "/authentication/mail", "PUT", {
    host: "127.0.0.1",
    port: smtp.address().port,
    security: "none",
    from: "noreply@provider.example",
    version: mail.version,
  });
  execFileSync("psql", [
    WMI_DATABASE_URL,
    "-qc",
    "UPDATE auth_settings SET public_url='https://core.example.com'; UPDATE users SET email='olga@northwind.example' WHERE username='olga'",
  ]);
  await olga.reload();
  await go(olga, "Email");
  await olga.getByLabel(fieldLabel("Sender Name")).fill("Northwind Hosting");
  await olga.getByRole("button", { name: "Save", exact: true }).click();
  await expect(olga.getByText("Saved.")).toBeVisible();
  await expect(olga.getByLabel(fieldLabel("Sender Name"))).toHaveValue(
    "Northwind Hosting",
  );

  await olga.getByRole("button", { name: "Edit Invitation" }).click();
  const words = olga.getByRole("dialog", { name: "Invitation Email" });
  expected.push("400");
  await words.getByLabel(fieldLabel("Subject")).fill("{password}");
  await words.getByRole("button", { name: "Save" }).click();
  await expect(
    words.getByText("This email knows {tenant} and {inviter}"),
  ).toBeVisible();
  await words.getByLabel(fieldLabel("Subject")).fill("Come to {tenant}");
  await words.getByLabel(fieldLabel("Opening")).fill("Hello from {inviter}.");
  await shot(olga, "wording");
  await words.getByRole("button", { name: "Save" }).click();
  await expect(words).toHaveCount(0);
  await expect(
    olga.getByRole("cell", { name: "Come to {tenant}" }),
  ).toBeVisible();
  await olga.getByRole("button", { name: "Send me a test Invitation" }).click();
  await expect(olga.getByText("Sent to olga@northwind.example.")).toBeVisible();
  expect(mails).toHaveLength(1);
  expect(mails[0]).toContain("Subject: Come to Northwind");
  expect(mails[0]).toContain("Northwind Hosting via ");

  await olga.getByRole("button", { name: "Create Signing Key" }).click();
  const key = await olga
    .getByLabel("Signing key", { exact: true })
    .inputValue();
  expect(key).toMatch(/^wmiwh_.{40,}$/);
  await olga.getByLabel(fieldLabel("Sent Through")).selectOption("own");
  await expect(olga.getByLabel(fieldLabel("From Address"))).toBeVisible();
  await shot(olga, "own-server");
  await olga.reload();
  await go(olga, "Email");
  await expect(
    olga.getByRole("button", { name: "Replace Signing Key" }),
  ).toBeVisible();
  await expect(olga.getByText(key)).toHaveCount(0);
  await shot(olga, "page");

  // An invitation goes out by itself.
  await go(olga, "Invitations");
  await olga.getByRole("button", { name: "Invite Someone" }).first().click();
  const invite = olga.getByRole("dialog", { name: "Invite Someone" });
  await invite
    .getByLabel(fieldLabel("Send the link to (optional)"))
    .fill("new@example.com");
  await shot(olga, "invite");
  await invite.getByRole("button", { name: "Create Invitation" }).click();
  await expect(
    olga.getByText("Invitation sent to new@example.com"),
  ).toBeVisible();
  await expect(
    olga.getByText("Sent to new@example.com", { exact: true }),
  ).toBeVisible();
  expect(mails).toHaveLength(2);
  await shot(olga, "invited");

  // Not a Viewer's page; and it fits a phone.
  await expect(
    vera.getByRole("navigation", { name: "Tenant pages" }).getByText("Email"),
  ).toHaveCount(0);
  await olga.setViewportSize({ width: 390, height: 844 });
  await olga.goto("/#tenant/email");
  await expect(olga.getByRole("heading", { name: "Sender" })).toBeVisible();
  expect(
    await olga.evaluate(
      () => document.documentElement.scrollWidth <= window.innerWidth,
    ),
  ).toBe(true);
  await shot(olga, "phone");
  expect(errors).toEqual([]);
  console.log("tenant-email: all checks passed");
} finally {
  await browser.close();
  smtp.close();
}
